package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"hermes/internal/clashapi"
	"hermes/internal/config"
	"hermes/internal/i18n"
	"hermes/internal/ping"
	"hermes/internal/subscription"
)

// Subscriptions and the picked server, kept in files/state.json (the app's
// private storage). Share links pasted without a subscription go into one
// "manual" group, as on Windows.

const (
	manualID = "manual"
	autoNode = "auto" // picked instead of a server: the fastest of the subscription
)

type sub struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	URL     string                 `json:"url,omitempty"`
	Nodes   []subscription.Node    `json:"nodes"`
	Updated time.Time              `json:"updated"`
	Info    *subscription.UserInfo `json:"info,omitempty"`
	// Ordered: the user moved its servers; a refresh keeps their order
	Ordered bool `json:"ordered,omitempty"`
	// DeviceID: its own x-hwid (subscription.OwnDeviceID); "": the common one
	DeviceID string `json:"device_id,omitempty"`
}

type state struct {
	Subs         []sub             `json:"subs"`
	SelSub       string            `json:"sel_sub,omitempty"`
	SelNode      string            `json:"sel_node,omitempty"`
	WasConnected bool              `json:"was_connected"`
	Countries    map[string]string `json:"countries,omitempty"` // by nodeKey
	Language     string            `json:"language,omitempty"`  // "en" (default) or "ru"
	Stack        string            `json:"stack,omitempty"`     // "" = mixed, "system", "gvisor"
	// the phone app (routing.go): routing profiles, which apps use the VPN
	Profiles      []config.Profile `json:"profiles,omitempty"`
	ActiveProfile string           `json:"active_profile,omitempty"`
	AppsMode      string           `json:"apps_mode,omitempty"`
	AppsList      []string         `json:"apps,omitempty"`
	VLESSCore     string           `json:"vless_core,omitempty"` // "xray": VLESS through Xray
	Chains        []chain          `json:"chains,omitempty"`     // chains.go
	// SubSettings: auto-update, how subscriptions are downloaded
	SubSettings subscription.Settings `json:"sub_settings,omitzero"`
	// DeviceID: this installation's x-hwid (subscription.NewDeviceID),
	// made on the first start; a backup returns it on Android only
	DeviceID string `json:"device_id,omitempty"`
	// DeviceSecret makes the subscriptions' own IDs; never sent
	DeviceSecret string `json:"device_secret,omitempty"`
	// Moved: new hosts of subscriptions, until the user is told (TakeNotice)
	Moved []string `json:"moved,omitempty"`
	// CustomLists: the user's own lists, list:name in rules
	CustomLists []config.CustomList `json:"custom_lists,omitempty"`
	// GroupOrder: the groups' IDs in the order the user put them
	GroupOrder []string `json:"group_order,omitempty"`
	// DNS servers the user set (config/dns.go); "" = the defaults
	RemoteDNS string `json:"remote_dns,omitempty"`
	DirectDNS string `json:"direct_dns,omitempty"`
}

func nodeKey(subID, tag string) string { return subID + "\x00" + tag }
func autoTag(subID string) string      { return "auto-" + subID }

func (st *state) sub(id string) *sub {
	if id == chainsID {
		return st.chainSub()
	}
	for i := range st.Subs {
		if st.Subs[i].ID == id {
			return &st.Subs[i]
		}
	}
	return nil
}

func (s *sub) has(tag string) bool {
	if tag == autoNode {
		return s.ID != chainsID && len(s.Nodes) > 1
	}
	for _, n := range s.Nodes {
		if n.Tag == tag {
			return true
		}
	}
	return false
}

// selection is the picked server, or the first one there is.
func (st *state) selection() (*sub, string) {
	if s := st.sub(st.SelSub); s != nil && s.has(st.SelNode) {
		return s, st.SelNode
	}
	for i := range st.Subs {
		if len(st.Subs[i].Nodes) > 0 {
			return &st.Subs[i], st.Subs[i].Nodes[0].Tag
		}
	}
	return nil, ""
}

// ---- persistence ----

func (st *state) path() string { return filepath.Join(dataDir, "state.json") }

func loadState() *state {
	st := &state{}
	if data, err := os.ReadFile(filepath.Join(dataDir, "state.json")); err == nil {
		_ = json.Unmarshal(data, st)
	}
	if st.Countries == nil {
		st.Countries = map[string]string{}
	}
	config.SetCustomLists(st.CustomLists)
	return st
}

func (st *state) save() error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := st.path() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path())
}

// ---- config ----

// built is a config with how its servers are named in it.
type built struct {
	cfg       []byte
	tags      map[string]string // nodeKey (and "auto" of each subscription) -> config tag
	order     []string          // node keys in outbound order (ping users)
	outbounds map[string][]byte // nodeKey -> outbound as in the subscription
	selected  string            // nodeKey the selector starts on
	missing   []string          // rule-sets left out: not downloaded yet
	xray      *config.Xray      // XHTTP servers Xray runs (xray.go); nil: none
	rules     map[string]string // servers of rules (ruleServers) as built
}

// ruleServers: the servers rules of the active profile send traffic
// through, each as it is now ("": gone, those rules block).
func (st *state) ruleServers() map[string]string {
	out := map[string]string{}
	p := st.activeProfile()
	if p == nil {
		return out
	}
	for _, r := range p.Routing().Servers() {
		fp := ""
		if r.Sub == chainsID {
			for _, c := range st.chainViews() {
				if c.name == r.Tag && !c.broken() {
					fp = string(st.fingerprint(chainsID, subscription.Node{Tag: c.name}))
				}
			}
		} else if s := st.sub(r.Sub); s != nil {
			for _, n := range s.Nodes {
				if n.Tag == r.Tag {
					fp = string(n.Outbound)
				}
			}
		}
		out[nodeKey(r.Sub, r.Tag)] = fp
	}
	return out
}

// build merges the servers of all subscriptions: a name found in several
// gets the subscription name in front; each subscription with two or more
// servers gets an "auto" group.
func (st *state) build(settings config.Settings) (*built, error) {
	s, tag := st.selection()
	if s == nil {
		return nil, errors.New(i18n.T("add a subscription or a server", "добавьте подписку или сервер"))
	}
	b, nodes, groups, err := st.configNodes()
	if err != nil {
		return nil, err
	}
	b.selected = nodeKey(s.ID, tag)
	b.missing = st.routingSettings(&settings)
	b.rules = st.ruleServers()
	settings.Selected = b.tags[b.selected]
	settings.ServerOutbound = func(r config.ServerRef) string { return b.tags[nodeKey(r.Sub, r.Tag)] }
	nodes, xr, err := config.SplitXray(nodes, "", config.RandomSecret(24), st.VLESSCore == "xray", freePort)
	if err != nil {
		return nil, err
	}
	settings.Xray, b.xray = xr, xr
	settings.AutoGroups = groups
	settings.RemoteDNS, settings.DirectDNS = st.RemoteDNS, st.DirectDNS
	cfg, err := config.Build(settings, nodes)
	if err != nil {
		return nil, err
	}
	out, err := withLogFile(cfg)
	if err != nil {
		return nil, err
	}
	b.cfg = []byte(out)
	return b, nil
}

// configNodes are all servers under their tags in the config, the chains'
// after the others; b gets their keys, tags and outbounds.
func (st *state) configNodes() (b *built, nodes []subscription.Node, groups []config.AutoGroup, err error) {
	count := map[string]int{}
	for _, x := range st.Subs {
		for _, n := range x.Nodes {
			count[n.Tag]++
		}
	}
	used := map[string]bool{}
	for t := range subscription.ReservedTags {
		used[t] = true
	}
	for _, x := range st.Subs {
		used[autoTag(x.ID)] = true
	}
	b = &built{tags: map[string]string{}, outbounds: map[string][]byte{}}
	groups = []config.AutoGroup{}
	for _, x := range st.Subs {
		var members []string
		for _, n := range x.Nodes {
			t := n.Tag
			if count[t] > 1 {
				t = x.Name + " · " + n.Tag
			}
			base := t
			for i := 2; used[t]; i++ {
				t = fmt.Sprintf("%s %d", base, i)
			}
			used[t] = true
			nn, err := subscription.WithTag(n, t)
			if err != nil {
				return nil, nil, nil, err
			}
			nodes = append(nodes, nn)
			k := nodeKey(x.ID, n.Tag)
			b.tags[k], b.outbounds[k] = t, n.Outbound
			b.order = append(b.order, k)
			members = append(members, t)
		}
		if len(members) > 1 {
			groups = append(groups, config.AutoGroup{Tag: autoTag(x.ID), Outbounds: members})
			b.tags[nodeKey(x.ID, autoNode)] = autoTag(x.ID)
		}
	}
	// chains: each server after the first goes through the one before it;
	// the middle ones are in the config only, the last is the chain
	unique := func(t string) string {
		base := t
		for i := 2; used[t]; i++ {
			t = fmt.Sprintf("%s %d", base, i)
		}
		used[t] = true
		return t
	}
	for _, c := range st.chainViews() {
		prev, ok := b.tags[nodeKey(c.entry().Sub, c.entry().Tag)]
		if !ok || c.broken() {
			continue // a server of the chain is gone
		}
		for i, n := range c.nodes[1:] {
			last := i == len(c.nodes)-2
			t := c.name
			if !last {
				t = fmt.Sprintf("%s · %d", c.name, i+2)
			}
			t = unique(t)
			nn, err := subscription.WithTag(*n, t)
			if err == nil {
				nn.Outbound, err = withDetour(nn.Outbound, prev)
			}
			if err != nil {
				return nil, nil, nil, err
			}
			nodes = append(nodes, nn)
			prev = t
			if !last {
				b.order = append(b.order, "") // keeps the ping users in step with the config
			} else {
				k := nodeKey(chainsID, c.name)
				b.tags[k], b.outbounds[k] = t, st.fingerprint(chainsID, subscription.Node{Tag: c.name})
				b.order = append(b.order, k)
			}
		}
	}
	return b, nodes, groups, nil
}

// settings for the TV: TUN through VpnService, no routing, a ping inbound;
// secrets are new for every run of the app.
func tvSettings() config.Settings {
	s := config.DefaultSettings()
	s.Android = true
	s.Routing = config.Routing{}
	s.LogLevel = "warn"
	if st != nil {
		s.Stack = st.Stack
	}
	return s
}

// ---- subscriptions ----

// AddSubscription adds an https subscription link (fetched now) or share
// links (vless://, hy2://…), which go into the "manual" group.
func AddSubscription(input string) error { return addSubscription(input, "", false) }

// AddFile adds a file's content (a subscription, links, a WireGuard .conf);
// WireGuard servers are named after the file.
func AddFile(content, fileName string) error {
	fileName = strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName))
	return addSubscription(content, fileName, false)
}

// addSubscription adds or refreshes; a refresh leaves the running
// connection as it is (Status.PendingChange tells of a changed server).
func addSubscription(input, fileName string, refresh bool) error {
	input = strings.TrimSpace(input)
	if input == "" {
		return errors.New(i18n.T("empty link", "пустая ссылка"))
	}
	var fetched *subscription.Fetched
	link, own := "", ""
	data := []byte(input)
	if isURL(input) {
		mu.Lock()
		own = st.ownDevice(input)
		mu.Unlock()
		f, err := fetch(context.Background(), input, own)
		if err != nil {
			return err
		}
		fetched, link, data = f, input, f.Data
	}
	r, err := subscription.Parse(data)
	if err != nil {
		if fetched != nil {
			err = fetched.Info.Explain(err)
		}
		return err
	}
	if r.Kind == subscription.KindFullConfig {
		return errors.New(i18n.T("complete sing-box configs are not supported on the TV yet", "полные конфиги sing-box на ТВ пока не поддерживаются"))
	}
	if len(r.Nodes) == 0 {
		return errors.New(i18n.T("no servers in the subscription", "серверов в подписке нет"))
	}
	if fileName != "" {
		for i, n := range r.Nodes { // "WireGuard <host>" is a made-up name
			if n.Type == "wireguard" && strings.HasPrefix(n.Tag, "WireGuard ") {
				if r.Nodes[i], err = subscription.WithTag(n, fileName); err != nil {
					return err
				}
			}
		}
	}
	mu.Lock()
	if link == "" {
		m := st.sub(manualID)
		if m == nil {
			st.Subs = append(st.Subs, sub{ID: manualID, Name: i18n.T("Servers", "Серверы")})
			m = &st.Subs[len(st.Subs)-1]
		}
		taken := map[string]bool{}
		for _, n := range m.Nodes {
			taken[n.Tag] = true
		}
		for _, n := range r.Nodes {
			t := n.Tag
			for i := 2; taken[t]; i++ {
				t = fmt.Sprintf("%s %d", n.Tag, i)
			}
			taken[t] = true
			nn, err := subscription.WithTag(n, t)
			if err != nil {
				mu.Unlock()
				return err
			}
			m.Nodes = append(m.Nodes, nn)
		}
		m.Updated = time.Now()
	} else {
		s := st.byLink(link)
		if s == nil && fetched.NewURL != "" { // the old link of one that moved
			s = st.byLink(fetched.NewURL)
		}
		if s == nil {
			st.Subs = append(st.Subs, sub{ID: config.RandomSecret(8), URL: link, DeviceID: own})
			s = &st.Subs[len(st.Subs)-1]
		}
		s.Name = or(fetched.Title, s.Name, hostName(or(fetched.NewURL, link)))
		// the new link, unless another subscription has it already
		if to := fetched.NewURL; to != "" && st.byLink(to) == nil {
			s.URL = to
			st.Moved = subscription.AddMoved(st.Moved, to)
		}
		if s.Ordered {
			r.Nodes = subscription.KeepOrder(s.Nodes, r.Nodes)
		}
		s.Nodes, s.Updated, s.Info = r.Nodes, time.Now(), fetched.Info
	}
	err = st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	if refresh {
		notify()
	} else {
		applyChange()
	}
	return nil
}

// byLink finds a subscription by its link.
func (st *state) byLink(link string) *sub {
	for i := range st.Subs {
		if st.Subs[i].URL != "" && subscription.SameLink(st.Subs[i].URL, link) {
			return &st.Subs[i]
		}
	}
	return nil
}

// TakeNotice returns what the user should be told once, or "".
func TakeNotice() string {
	mu.Lock()
	defer mu.Unlock()
	text := subscription.MovedNotice(st.Moved)
	if text != "" {
		st.Moved = nil
		_ = st.save()
	}
	return text
}

// deviceID is this installation's x-hwid, made when there is none; "" if it
// can't be kept: it would be a new device each time.
func (st *state) deviceID() string {
	if st.DeviceID == "" {
		st.DeviceID = subscription.NewDeviceID()
		if err := st.save(); err != nil {
			st.DeviceID = ""
		}
	}
	return st.DeviceID
}

// deviceSecret is made when first needed, like deviceID.
func (st *state) deviceSecret() string {
	if st.DeviceSecret == "" {
		st.DeviceSecret = subscription.NewDeviceID()
		if err := st.save(); err != nil {
			st.DeviceSecret = ""
		}
	}
	return st.DeviceSecret
}

// ownDevice is the own ID of the subscription with a link, there already or
// about to be added; "" if it goes by the common one.
func (st *state) ownDevice(link string) string {
	if s := st.byLink(link); s != nil {
		return s.DeviceID
	}
	if !st.SubSettings.OwnDevice {
		return ""
	}
	secret := st.deviceSecret()
	if secret == "" {
		return ""
	}
	return subscription.OwnDeviceID(secret, link)
}

// SetOwnDevice: subscriptions added from now on get an ID of their own, or
// not; the ones there keep what they have.
func SetOwnDevice(on bool) error {
	mu.Lock()
	st.SubSettings.OwnDevice = on
	err := st.save()
	mu.Unlock()
	notify()
	return err
}

// fetch downloads a subscription as the settings say: with their
// User-Agent, and past the VPN (protected sockets) when asked. It follows
// the panel to a new address (Fetched.NewURL). own is its own device ID.
func fetch(ctx context.Context, link, own string) (*subscription.Fetched, error) {
	mu.Lock()
	set := st.SubSettings
	id, model := set.Device(st.deviceID(), own)
	mu.Unlock()
	o := subscription.FetchOptions{UserAgent: set.Agent(), DeviceID: id, DeviceModel: model}
	if h, err := plat.getHost(); set.Direct && err == nil {
		d := &net.Dialer{Timeout: 15 * time.Second, Control: func(_, _ string, c syscall.RawConn) error {
			var perr error
			if err := c.Control(func(fd uintptr) { perr = h.ProtectSocket(int32(fd)) }); err != nil {
				return err
			}
			return perr
		}}
		o.Dial = d.DialContext
	}
	return subscription.FetchMoved(ctx, link, o, func(r *subscription.Result) bool {
		return r.Kind != subscription.KindFullConfig // not supported here
	})
}

// SetSubSettings changes how subscriptions are kept up to date.
func SetSubSettings(autoUpdate bool, minutes int, direct bool, userAgent string) error {
	if minutes < subscription.MinMinutes || minutes > subscription.MaxMinutes {
		return i18n.E("the interval is from %d minutes to 30 days", "интервал — от %d минут до 30 дней", subscription.MinMinutes)
	}
	userAgent = strings.TrimSpace(userAgent)
	if len(userAgent) > 200 || strings.ContainsAny(userAgent, "\r\n") {
		return errors.New(i18n.T("invalid User-Agent", "неверный User-Agent"))
	}
	set := subscription.Settings{Minutes: minutes, Direct: direct, UserAgent: userAgent}
	if !autoUpdate {
		set.AutoUpdate = new(bool)
	}
	mu.Lock()
	set.HideDevice, set.DeviceModel, set.OwnDevice = st.SubSettings.HideDevice, st.SubSettings.DeviceModel, st.SubSettings.OwnDevice
	st.SubSettings = set
	err := st.save()
	mu.Unlock()
	notify()
	return err
}

// SetDevice sets what panels are told about this device: whether its ID and
// name are sent, and the name ("": the made-up one).
func SetDevice(send bool, model string) error {
	model, err := subscription.CheckDeviceModel(model)
	if err != nil {
		return err
	}
	mu.Lock()
	st.SubSettings.HideDevice, st.SubSettings.DeviceModel = !send, model
	err = st.save()
	mu.Unlock()
	notify()
	return err
}

// NewDeviceName gives the device another made-up name, "Amber Fox"
// (two words) or "river-54".
func NewDeviceName(twoWords bool) error {
	mu.Lock()
	send, old := !st.SubSettings.HideDevice, st.SubSettings.DeviceModel
	mu.Unlock()
	return SetDevice(send, subscription.NewDeviceName(twoWords, old))
}

// Reconnect restarts the running core (to apply a changed server).
func Reconnect() error {
	err := reload()
	notify()
	return err
}

// RefreshSubscription downloads a subscription again.
func RefreshSubscription(id string) error {
	mu.Lock()
	s := st.sub(id)
	link := ""
	if s != nil {
		link = s.URL
	}
	mu.Unlock()
	if link == "" {
		return errors.New(i18n.T("added without a link, nothing to refresh", "эта группа добавлена без ссылки — обновлять нечего"))
	}
	return addSubscription(link, "", true)
}

// refreshStale refreshes the subscriptions that are due (every N hours
// unless turned off), quietly.
func refreshStale() {
	mu.Lock()
	var links []string
	for _, s := range st.Subs {
		if s.URL != "" && st.SubSettings.Due(s.Updated) {
			links = append(links, s.URL)
		}
	}
	mu.Unlock()
	for _, l := range links {
		_ = addSubscription(l, "", true)
	}
}

// DeleteSubscription removes a subscription (or the manual group, or all
// chains).
func DeleteSubscription(id string) error {
	mu.Lock()
	if id == chainsID {
		st.Chains = nil
	}
	for i := range st.Subs {
		if st.Subs[i].ID == id {
			st.Subs = append(st.Subs[:i], st.Subs[i+1:]...)
			break
		}
	}
	err := st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	applyChange()
	return nil
}

// Select picks a server ("auto" for the fastest of the subscription).
// A server the running core has is switched to on the fly.
func Select(subID, tag string) error {
	mu.Lock()
	s := st.sub(subID)
	if s == nil || !s.has(tag) {
		mu.Unlock()
		return errors.New(i18n.T("no such server", "такого сервера нет"))
	}
	if why := st.refused(subID, tag); why != "" {
		mu.Unlock()
		return &config.RefusedError{Tag: tag, Reason: why}
	}
	st.SelSub, st.SelNode = subID, tag
	err := st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	applyChange()
	return nil
}

// refused is why the core refuses a server, or one of a chain; "" if it
// doesn't.
func (st *state) refused(subID, tag string) string {
	if subID == chainsID {
		for _, h := range st.chainHops(tag) {
			if why := st.refused(h.Sub, h.Tag); why != "" {
				return why
			}
		}
		return ""
	}
	if s := st.sub(subID); s != nil {
		for _, n := range s.Nodes {
			if n.Tag == tag {
				return refusals.Reason(nodeKey(subID, tag), n.Outbound)
			}
		}
	}
	return ""
}

// applyChange follows a change: a running core switches its selector if it
// has the picked server as it is now, and restarts with the new config
// otherwise. Other changes wait for the next start.
func applyChange() {
	defer notify()
	mu.Lock()
	if server == nil || run == nil {
		mu.Unlock()
		return
	}
	s, tag := st.selection()
	if s == nil {
		mu.Unlock()
		return
	}
	key := nodeKey(s.ID, tag)
	liveTag, inConfig := run.tags[key]
	if inConfig && tag != autoNode {
		for _, n := range s.Nodes {
			if n.Tag == tag && string(run.outbounds[key]) != string(st.fingerprint(s.ID, n)) {
				inConfig = false // the server's settings changed
			}
		}
	}
	if inConfig && tag == autoNode {
		for _, n := range s.Nodes {
			if _, ok := run.outbounds[nodeKey(s.ID, n.Tag)]; !ok {
				inConfig = false // the group lacks new servers
			}
		}
	}
	if !maps.Equal(run.rules, st.ruleServers()) {
		inConfig = false // a server of a rule changed or is gone
	}
	c := clash
	mu.Unlock()
	if inConfig && c != nil {
		if key == runSelected() {
			return
		}
		// Xray up when the new server goes through it, down when not
		mu.Lock()
		xerr := syncXrayLocked(run, key)
		mu.Unlock()
		// refused by Xray only now: picked all the same, nothing goes out
		if refused := (*config.RefusedError)(nil); xerr != nil && !errors.As(xerr, &refused) {
			_ = reload()
			return
		}
		if err := c.Select(context.Background(), "proxy-out", liveTag); err == nil {
			setRunSelected(key)
			if tag == autoNode {
				go testAuto(liveTag)
			}
			return
		}
	}
	_ = reload()
}

func testAuto(group string) {
	mu.Lock()
	c := clash
	mu.Unlock()
	if c != nil {
		_, _ = c.GroupDelay(context.Background(), group, config.URLTestURL, 5*time.Second)
		notify()
	}
}

// ---- ping ----

// Ping measures all servers (delay and exit country). It may return an error
// after that: some servers couldn't be tested.
func Ping() error {
	mu.Lock()
	var p pending
	var left error
	if server != nil && run != nil {
		var err error
		if p, err = pendingLocked(); err != nil {
			p, left = pending{}, newNotTested(err)
		}
		if len(p.fresh) > 0 && p.needsReload() {
			p = pending{}
			if s, tag := st.selection(); s == nil || nodeKey(s.ID, tag) != runSel { // ping must not move the user to another server
				left = errors.New(i18n.T("new servers weren't tested: the server in use is gone from its subscription. Pick another one and ping again",
					"новые серверы не проверены: сервера, через который вы подключены, больше нет в подписке. Выберите другой и повторите пинг"))
			} else {
				mu.Unlock()
				if err := reload(); err != nil {
					return err
				}
				mu.Lock()
			}
		}
	}
	if server == nil || run == nil {
		mu.Unlock()
		return errors.New(i18n.T("ping goes through the VPN: connect first", "пинг измеряется через VPN — сначала подключитесь"))
	}
	order := make([]string, len(run.order))
	for i, k := range run.order {
		order[i] = run.tags[k]
	}
	keys := append([]string{}, run.order...)
	slow := ping.Slow(st.Countries, keys, order)
	s := settings
	// Xray up for the test when the picked server doesn't keep it running:
	// its servers would show no reply. Down again after, unless needed.
	b, upForPing := run, false
	if b.xray != nil && xrayInstance == nil {
		upForPing = runXray(b) == nil
	}
	mu.Unlock()
	type apart struct {
		res map[string]ping.Result
		err error
	}
	fresh := make(chan apart, 1)
	go func() {
		if len(p.fresh) == 0 {
			fresh <- apart{}
			return
		}
		r, err := pingApart(p)
		fresh <- apart{r, err}
	}()
	res := ping.ViaInbound(s, order, slow)
	news := <-fresh
	if news.err != nil {
		left = newNotTested(news.err)
	}
	mu.Lock()
	if upForPing && run == b {
		_ = syncXrayLocked(b, runSel)
	}
	for i, k := range keys {
		if k == "" { // a middle server of a chain, not in the list
			continue
		}
		r := res[order[i]]
		delays[k] = r.Delay
		r.Remember(st.Countries, k)
		for now, old := range p.renamed {
			if old == k {
				delays[now] = r.Delay
				r.Remember(st.Countries, now)
			}
		}
	}
	for k, r := range news.res {
		delays[k] = r.Delay
		r.Remember(st.Countries, k)
	}
	_ = st.save()
	mu.Unlock()
	notify()
	return left
}

// ---- status for the screen ----

type nodeView struct {
	Tag     string `json:"tag"`
	Type    string `json:"type"`
	Delay   int    `json:"delay"` // ms; 0 unknown, -1 failed
	Country string `json:"country,omitempty"`
	// Refused: why the core refuses this server ("" if it doesn't)
	Refused string `json:"refused,omitempty"`
	// Hops: a chain's servers in order, for flags and editing
	Hops []hopView `json:"hops,omitempty"`
}

type hopView struct {
	Sub     string `json:"sub"`
	Tag     string `json:"tag"`
	Country string `json:"country,omitempty"`
}

type subView struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	Manual  bool                   `json:"manual"`
	HasURL  bool                   `json:"has_url"`
	URL     string                 `json:"url,omitempty"`
	Updated time.Time              `json:"updated"`
	Info    *subscription.UserInfo `json:"info,omitempty"`
	CanAuto bool                   `json:"can_auto"`
	Chains  bool                   `json:"chains"`
	// Device: the name its panel shows, when it has an ID of its own
	Device string     `json:"device,omitempty"`
	Nodes  []nodeView `json:"nodes"`
}

type statusView struct {
	Running bool      `json:"running"`
	Subs    []subView `json:"subs"`
	SelSub  string    `json:"sel_sub"`
	SelNode string    `json:"sel_node"`
	AutoNow string    `json:"auto_now"` // the server "auto" uses now
	Version string    `json:"version"`
	// XrayVersion: set while Xray runs the picked server
	XrayVersion string `json:"xray_version,omitempty"`
	Up          int64  `json:"up"`   // bytes per second
	Down        int64  `json:"down"` // bytes per second
	Language    string `json:"language"`
	Stack       string `json:"stack"`
	// VLESSCore: "sing-box" or "xray" for VLESS servers sing-box can run
	VLESSCore string `json:"vless_core"`
	// PendingChange: the server in use changed in its subscription; the
	// connection keeps the old settings until a reconnect
	PendingChange bool `json:"pending_change"`
	// subscriptions
	SubAutoUpdate bool   `json:"sub_auto_update"`
	SubMinutes    int    `json:"sub_minutes"`
	SubDirect     bool   `json:"sub_direct"`
	SubUserAgent  string `json:"sub_user_agent"`
	SubDefaultUA  string `json:"sub_default_ua"`
	SendDevice    bool   `json:"send_device"`  // x-hwid and x-device-model
	DeviceModel   string `json:"device_model"` // "" = DeviceName
	DeviceName    string `json:"device_name"`  // the made-up one
	OwnDevice     bool   `json:"own_device"`   // new subscriptions get their own
	// DNS servers the user set; "" = the defaults
	RemoteDNS string `json:"remote_dns"`
	DirectDNS string `json:"direct_dns"`
}

// Status describes everything the screen shows, as JSON.
func Status() string {
	mu.Lock()
	v := statusView{Running: server != nil, Subs: []subView{}, Version: Version(), XrayVersion: xrayRunningVersion(),
		Up: traffic.Up, Down: traffic.Down,
		Language: st.lang(), Stack: st.Stack, VLESSCore: cmpOr(st.VLESSCore, "sing-box"),
		SubAutoUpdate: st.SubSettings.Auto(), SubMinutes: int(st.SubSettings.Interval() / time.Minute),
		SubDirect:    st.SubSettings.Direct,
		SubUserAgent: st.SubSettings.UserAgent, SubDefaultUA: subscription.UserAgent,
		SendDevice: !st.SubSettings.HideDevice, DeviceModel: st.SubSettings.DeviceModel,
		DeviceName: subscription.DeviceName(st.deviceID()), OwnDevice: st.SubSettings.OwnDevice,
		RemoteDNS: st.RemoteDNS, DirectDNS: st.DirectDNS}
	s, tag := st.selection()
	if s != nil {
		v.SelSub, v.SelNode = s.ID, tag
		key := nodeKey(s.ID, tag)
		if run != nil && tag != autoNode && key == runSel {
			for _, n := range s.Nodes {
				if old, ok := run.outbounds[key]; n.Tag == tag && ok && string(old) != string(st.fingerprint(s.ID, n)) {
					v.PendingChange = true
				}
			}
		}
	}
	all := st.Subs
	if cs := st.chainSub(); cs != nil {
		all = append(append([]sub{}, all...), *cs)
	}
	for _, x := range all {
		sv := subView{ID: x.ID, Name: x.Name, Manual: x.ID == manualID, HasURL: x.URL != "", URL: x.URL,
			Updated: x.Updated, Info: x.Info, CanAuto: x.has(autoNode), Chains: x.ID == chainsID, Nodes: []nodeView{}}
		if x.DeviceID != "" {
			_, sv.Device = st.SubSettings.Device("", x.DeviceID)
		}
		for _, n := range x.Nodes {
			k := nodeKey(x.ID, n.Tag)
			nv := nodeView{Tag: n.Tag, Type: subscription.Label(n), Delay: delays[k], Country: st.Countries[k], Refused: st.refused(x.ID, n.Tag)}
			if x.ID == chainsID {
				nv.Type = st.chainLabel(n.Tag)
				for _, h := range st.chainHops(n.Tag) {
					nv.Hops = append(nv.Hops, hopView{Sub: h.Sub, Tag: h.Tag, Country: st.Countries[nodeKey(h.Sub, h.Tag)]})
				}
				if nv.Country == "" && len(nv.Hops) > 0 { // not tested yet: the last server's
					nv.Country = nv.Hops[len(nv.Hops)-1].Country
				}
			}
			sv.Nodes = append(sv.Nodes, nv)
		}
		v.Subs = append(v.Subs, sv)
	}
	st.sortGroups(v.Subs)
	c := clash
	var group string
	var reverse map[string]string
	if s != nil && tag == autoNode && run != nil {
		group = run.tags[nodeKey(s.ID, autoNode)]
		reverse = map[string]string{}
		for k, t := range run.tags {
			if strings.HasPrefix(k, s.ID+"\x00") {
				reverse[t] = strings.TrimPrefix(k, s.ID+"\x00")
			}
		}
	}
	mu.Unlock()
	if group != "" && c != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if g, err := c.Group(ctx, group); err == nil {
			v.AutoNow = reverse[g.Now]
		}
		cancel()
	}
	data, _ := json.Marshal(v)
	return string(data)
}

// ---- helpers ----

func isURL(s string) bool {
	return !strings.ContainsAny(s, " \n") && (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://"))
}

func hostName(link string) string {
	if u, err := url.Parse(link); err == nil && u.Hostname() != "" {
		return strings.TrimPrefix(u.Hostname(), "www.")
	}
	return i18n.T("Subscription", "Подписка")
}

func or(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func newClash(s config.Settings) *clashapi.Client {
	return clashapi.New(fmt.Sprintf("127.0.0.1:%d", s.ClashPort), s.ClashSecret)
}

// ShareLinks are the links of a subscription's servers, one per line, or
// of one server (tag not ""); servers without a link are left out.
func ShareLinks(subID, tag string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	s := st.sub(subID)
	if s == nil {
		return "", errors.New(i18n.T("no such subscription", "такой подписки нет"))
	}
	var out []string
	for _, n := range s.Nodes {
		if (tag == "" || n.Tag == tag) && n.ShareLink() != "" {
			out = append(out, n.ShareLink())
		}
	}
	if len(out) == 0 {
		return "", errors.New(i18n.T("no link to copy: the servers came from a JSON subscription or were added before links were kept (refresh the subscription)",
			"нечего копировать: серверы из JSON-подписки или добавлены до того, как Hermes стал хранить ссылки (обновите подписку)"))
	}
	return strings.Join(out, "\n"), nil
}

// DeleteNode removes one server of the manual group (servers of a
// subscription come with it and go with it).
func DeleteNode(subID, tag string) error {
	mu.Lock()
	s := st.sub(subID)
	if s == nil || subID != manualID || !s.has(tag) {
		mu.Unlock()
		return i18n.E("server %q can't be deleted here", "сервер %q здесь удалить нельзя", tag)
	}
	s.Nodes = slices.DeleteFunc(s.Nodes, func(n subscription.Node) bool { return n.Tag == tag })
	delete(delays, nodeKey(subID, tag))
	if len(s.Nodes) == 0 {
		st.Subs = slices.DeleteFunc(st.Subs, func(x sub) bool { return x.ID == manualID })
	}
	err := st.save()
	mu.Unlock()
	if err != nil {
		return err
	}
	applyChange()
	return nil
}

// EditNode puts the server of an edited link in place of one of the manual
// group; a new name carries the selection, chains and rules with it. It returns
// the server's name.
func EditNode(subID, tag, link string) (string, error) {
	mu.Lock()
	s := st.sub(subID)
	if s == nil || subID != manualID || !s.has(tag) {
		mu.Unlock()
		return "", i18n.E("server %q can't be edited here", "сервер %q здесь изменить нельзя", tag)
	}
	n, err := subscription.Edited(s.Nodes, tag, link)
	if err != nil {
		mu.Unlock()
		return "", err
	}
	s.Nodes[slices.IndexFunc(s.Nodes, func(x subscription.Node) bool { return x.Tag == tag })] = n
	oldKey := nodeKey(subID, tag)
	delete(delays, oldKey)
	delete(st.Countries, oldKey) // the address may be another one
	delete(st.Countries, nodeKey(subID, n.Tag))
	if n.Tag != tag {
		if st.SelSub == subID && st.SelNode == tag {
			st.SelNode = n.Tag
		}
		config.RenameServer(st.Profiles, config.ServerRef{Sub: subID, Tag: tag}, config.ServerRef{Sub: subID, Tag: n.Tag})
		before := st.chainViews() // chains are named after their servers
		for ci := range st.Chains {
			c := &st.Chains[ci]
			c.Hops, c.Entry, c.Exit = c.hops(), nil, nil
			for hi := range c.Hops {
				if c.Hops[hi] == (nodeRef{subID, tag}) {
					c.Hops[hi].Tag = n.Tag
				}
			}
		}
		after, picked := st.chainViews(), st.SelNode
		for i, v := range before {
			if st.SelSub == chainsID && v.name == picked {
				st.SelNode = after[i].name
			}
			if v.name != after[i].name { // rules follow
				config.RenameServer(st.Profiles, config.ServerRef{Sub: chainsID, Tag: v.name}, config.ServerRef{Sub: chainsID, Tag: after[i].name})
			}
		}
	}
	err = st.save()
	mu.Unlock()
	if err != nil {
		return "", err
	}
	applyChange()
	return n.Tag, nil
}
