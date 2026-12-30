// Package app is the client logic behind the GUI: subscription, settings,
// connecting, node selection, stats. It knows nothing about Wails; the GUI
// wraps *Service and receives events through the emitter.
package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"hermes/internal/clashapi"
	"hermes/internal/config"
	"hermes/internal/core"
	"hermes/internal/i18n"
	"hermes/internal/killswitch"
	"hermes/internal/ping"
	"hermes/internal/rulesets"
	"hermes/internal/subscription"
	"hermes/internal/version"
)

const (
	EventStatus  = "status"  // Status
	EventTraffic = "traffic" // clashapi.Traffic, once a second while connected

	subMaxAge = 12 * time.Hour
)

type Options struct {
	DataDir    string // state.json and the core's work dir live here
	Binary     string // sing-box.exe
	DisableTUN bool   // development builds: mixed inbound only
	MixedPort  int    // overrides persisted value when non-zero
	ClashPort  int
	PingPort   int
	// KillSwitch blocks traffic outside the tunnel while connected (WFP;
	// needs admin). Off in dev builds and tests.
	KillSwitch bool
	// ManageAutostart lets Startup re-register the logon task for this exe
	// (moved to another folder, or made by an older version). Only the
	// real client: dev builds and tests must not touch the user's task.
	ManageAutostart bool
	// DebugLog: the core logs everything (debug level) into this file, for
	// finding out what happens to an app's traffic. Off: "".
	DebugLog string
}

type Service struct {
	opts Options
	st   store
	mgr  *core.Manager

	mu           sync.Mutex
	p            *Persisted
	bin          *core.Binary
	binErr       error
	lastErr      error    // error outside the core: build/validation/import
	autostart    bool     // cached: querying the task scheduler is slow
	missingLists []string // rule-set tags the running config lacks
	ruleSetErr   string
	delays       map[string]int // by nodeKey
	// the running config: node keys in outbound order and their tags there;
	// fullSub is set when a subscription's own config runs
	runKeys      []string
	runTags      map[string]string
	fullSub      string
	runOutbounds map[string][]byte // nodeKey -> outbound as in the subscription
	refusals     config.Refusals   // servers the core refuses (refused.go)
	runRules     map[string]string // servers of rules (ruleServersLocked) as built
	runFull      []byte            // the complete config when fullSub runs
	runSelected  string            // nodeKey the core's selector points at
	autoNow      string            // server "Auto" uses now (watchAuto)
	ruleSetBusy  bool              // lists are being downloaded
	ksActive     bool              // kill switch rules installed
	ksCfg        []byte            // the config they were made for
	// under ksMu, held while the rules change
	ksMu       sync.Mutex
	ksRun      *killswitch.Config // the rules in place, if this run made them
	ksFolders  []string           // folders of direct rules and the programs in them
	ksExes     []string
	tzNow      string // the server's time zone Windows has now (IANA)
	tzLastErr  string // why the last time zone change failed
	regionFail string // why the last country change failed
	// automatic reconnect after the core died while connected
	retryTimer    *time.Timer
	retryAttempt  int
	retryAt       time.Time
	clash         *clashapi.Client
	group         string // selector the UI drives
	cancelTraffic context.CancelFunc
	emit          func(name string, data any)
	// Xray for the servers sing-box can't dial (xray.go)
	xray    xrayState
	runXray *config.Xray // what the config built last needs
	// a newer Hermes on GitHub (update.go)
	upd updState
	// connMu lets one connection attempt run at a time: an automatic retry
	// and the user's Reconnect must not start the core side by side
	connMu sync.Mutex
}

func New(opts Options) (*Service, error) {
	s := &Service{
		opts:   opts,
		st:     store{dir: opts.DataDir},
		delays: map[string]int{},
		emit:   func(string, any) {},
	}
	p, err := s.st.load()
	if err != nil {
		return nil, i18n.E("could not read settings: %w", "не удалось прочитать настройки: %w", err)
	}
	s.p = p
	s.deviceIDLocked()
	SetLogFile(p.LogFile)

	// cache.db of earlier versions: the core no longer keeps one
	_ = os.Remove(filepath.Join(opts.DataDir, "run", "cache.db"))

	s.mgr, err = core.NewManager(core.Options{
		Binary:  opts.Binary,
		WorkDir: filepath.Join(opts.DataDir, "run"),
		OnState: s.onCoreState,
		Check:   s.checkRun,
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// SetEmitter connects the service to the GUI event bus.
func (s *Service) SetEmitter(emit func(name string, data any)) {
	s.mu.Lock()
	s.emit = emit
	s.mu.Unlock()
}

// Startup probes the core and refreshes a stale subscription. With
// autostart it reconnects if the client was connected when it last ran.
func (s *Service) Startup(autostart bool) {
	t0 := time.Now()
	bin, err := core.ProbeBinary(context.Background(), s.opts.Binary, core.PinnedSHA256)
	Logf("startup: core checked in %s (err: %v)", since(t0), err)
	auto := autostartEnabled()
	if auto && s.opts.ManageAutostart {
		if exe, err := os.Executable(); err == nil && !autostartCurrent(exe) {
			_ = setAutostart(exe, true)
		}
	}
	s.mu.Lock()
	s.bin, s.binErr = bin, err
	s.autostart = auto
	var stale []string
	for _, sub := range s.p.Subs {
		if sub.URL != "" && s.p.SubSettings.Due(sub.Updated) {
			stale = append(stale, sub.ID)
		}
	}
	reconnect := autostart && s.p.WasConnected
	wasConnected := s.p.WasConnected
	s.mu.Unlock()
	if s.opts.KillSwitch {
		// rules left by a crash stay while the user meant to be connected;
		// leftovers without that intent are removed
		if on, err := killswitch.Enabled(); err == nil && on {
			if wasConnected {
				s.mu.Lock()
				s.ksActive = true
				s.mu.Unlock()
			} else {
				_ = s.disableKillSwitch()
			}
		}
	}
	s.emitStatus()

	go func() {
		// connect first: right after logon the network may not be up, and
		// the kill switch left from the last session blocks direct access
		if reconnect {
			Logf("startup: reconnecting (was connected)")
			_ = s.Connect()
		} else {
			_ = s.restoreTimeZone() // left changed by a crash
			_ = s.restoreRegion()
		}
		for _, id := range stale {
			_ = s.RefreshSubscription(id)
		}
		s.autoRefresh()
	}()
	go s.updateChecks()
}

// autoRefresh refreshes the subscriptions that are due (Settings: every N
// minutes unless turned off), checking every minute while Hermes runs.
func (s *Service) autoRefresh() {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for range tick.C {
		s.mu.Lock()
		var due []string
		for _, sub := range s.p.Subs {
			if sub.URL != "" && s.p.SubSettings.Due(sub.Updated) {
				due = append(due, sub.ID)
			}
		}
		s.mu.Unlock()
		for _, id := range due {
			_ = s.RefreshSubscription(id)
		}
	}
}

// deviceIDLocked is this installation's x-hwid, made when there is none;
// "" if it can't be kept: it would be a new device each time.
func (s *Service) deviceIDLocked() string {
	if s.p.DeviceID == "" {
		s.p.DeviceID = subscription.NewDeviceID()
		if err := s.st.save(s.p); err != nil {
			s.p.DeviceID = ""
		}
	}
	return s.p.DeviceID
}

// deviceSecretLocked is made when first needed, like deviceIDLocked.
func (s *Service) deviceSecretLocked() string {
	if s.p.DeviceSecret == "" {
		s.p.DeviceSecret = subscription.NewDeviceID()
		if err := s.st.save(s.p); err != nil {
			s.p.DeviceSecret = ""
		}
	}
	return s.p.DeviceSecret
}

// ownDevice is the own ID of the subscription with a link, there already or
// about to be added; "" if it goes by the common one.
func (s *Service) ownDevice(link string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub := s.p.byLink(link); sub != nil {
		return sub.DeviceID
	}
	if !s.p.SubSettings.OwnDevice {
		return ""
	}
	secret := s.deviceSecretLocked()
	if secret == "" {
		return ""
	}
	return subscription.OwnDeviceID(secret, link)
}

// SetOwnDevice: subscriptions added from now on get an ID of their own, or
// not; the ones there keep what they have.
func (s *Service) SetOwnDevice(on bool) error {
	s.mu.Lock()
	s.p.SubSettings.OwnDevice = on
	err := s.st.save(s.p)
	s.mu.Unlock()
	s.emitStatus()
	return err
}

// fetch downloads a subscription as the settings say: with their
// User-Agent, and past the tunnel when asked and connected. It follows the
// panel to a new address (Fetched.NewURL). own is its own device ID.
func (s *Service) fetch(ctx context.Context, link, own string) (*subscription.Fetched, error) {
	s.mu.Lock()
	set, noTUN := s.p.SubSettings, s.noTUNLocked()
	id, model := set.Device(s.deviceIDLocked(), own)
	s.mu.Unlock()
	o := subscription.FetchOptions{UserAgent: set.Agent(), DeviceID: id, DeviceModel: model}
	if set.Direct && s.running() && !noTUN {
		o.Dial = directDialer()
	}
	return subscription.FetchMoved(ctx, link, o, func(*subscription.Result) bool { return true })
}

// Shutdown (Quit) stops the core and lifts the kill switch: quitting is a
// deliberate disconnect. WasConnected stays for the next autostart.
func (s *Service) Shutdown() {
	Logf("quit")
	s.cancelRetry()
	s.stopTraffic()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.stopCore(ctx)
	s.stopXray()
	_ = s.disableKillSwitch()
	_ = s.restoreTimeZone()
	_ = s.restoreRegion()
}

// ShutdownNow is Shutdown when Windows logs off or shuts down: the cores are
// killed, the kill switch and the time zone put back within its few seconds.
// WasConnected stays, so the next logon connects again.
func (s *Service) ShutdownNow() {
	Logf("quit: Windows is shutting down")
	s.cancelRetry()
	s.stopTraffic()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.mgr.Kill(ctx)
	s.stopXray()
	_ = s.disableKillSwitch()
	_ = s.restoreTimeZone()
	_ = s.restoreRegion()
}

// ---- status ----

type ErrorInfo struct {
	Stage   string `json:"stage,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Raw     string `json:"raw,omitempty"`
}

type NodeView struct {
	Tag   string `json:"tag"`
	Type  string `json:"type"`
	Delay int    `json:"delay"` // ms; 0 = unknown, -1 = failed
	// Country the server exits in ("DE"), from the last ping test
	Country string `json:"country,omitempty"`
	Broken  bool   `json:"broken,omitempty"` // a chain whose server is gone
	// Refused: why the core refuses this server ("" if it doesn't)
	Refused string `json:"refused,omitempty"`
	// Hops: a chain's servers in order, for flags and editing
	Hops []HopView `json:"hops,omitempty"`
}

// HopView is one server of a chain.
type HopView struct {
	Sub     string `json:"sub"`
	Tag     string `json:"tag"`
	Type    string `json:"type,omitempty"`    // "" when gone
	Country string `json:"country,omitempty"` // from its own ping test
}

type SubView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	URL      string     `json:"url"`
	Kind     string     `json:"kind"`
	Updated  time.Time  `json:"updated"`
	Skipped  int        `json:"skipped"`
	Nodes    []NodeView `json:"nodes"`
	Selected bool       `json:"selected"` // holds the picked server
	Manual   bool       `json:"manual"`   // pasted servers, not a subscription
	Chain    bool       `json:"chain"`    // the proxy chains
	CanAuto  bool       `json:"can_auto"` // offers "Auto"
	// Info: traffic used and allowed, expiry; from the panel, may be nil
	Info *subscription.UserInfo `json:"info,omitempty"`
	// Device: the name its panel shows, when it has an ID of its own
	Device string `json:"device,omitempty"`
}

type SettingsView struct {
	MTU       int    `json:"mtu"`
	Stack     string `json:"stack"`
	VLESSCore string `json:"vless_core"` // "sing-box" or "xray"
	// subscriptions
	SubAutoUpdate bool   `json:"sub_auto_update"`
	SubMinutes    int    `json:"sub_minutes"`
	SubDirect     bool   `json:"sub_direct"`
	SubUserAgent  string `json:"sub_user_agent"` // "" = the default
	SubDefaultUA  string `json:"sub_default_ua"`
	SendDevice    bool   `json:"send_device"`  // x-hwid and x-device-model
	DeviceModel   string `json:"device_model"` // "" = DeviceName
	DeviceName    string `json:"device_name"`  // the made-up one
	OwnDevice     bool   `json:"own_device"`   // new subscriptions get their own
	// the server's time zone for Windows: on, the zone set now, why not
	TZSync bool `json:"tz_sync"`
	// ProxyOnly: the core runs without a TUN, apps use SocksURL
	ProxyOnly bool   `json:"proxy_only"`
	TZNow     string `json:"tz_now,omitempty"`
	TZErr     string `json:"tz_err,omitempty"`
	// the server's country for Windows: on, the one set now, why not
	RegionSync bool   `json:"region_sync"`
	RegionNow  string `json:"region_now,omitempty"`
	RegionErr  string `json:"region_err,omitempty"`
	// LogFile: the journal goes to data\hermes.log too
	LogFile bool `json:"log_file"`
	// DNS servers the user set ("" = the defaults)
	RemoteDNS string `json:"remote_dns"`
	DirectDNS string `json:"direct_dns"`
}

type Status struct {
	State         core.State       `json:"state"`
	Error         *ErrorInfo       `json:"error,omitempty"`
	CoreVersion   string           `json:"core_version,omitempty"`
	XrayVersion   string           `json:"xray_version,omitempty"` // set while Xray runs the picked server
	Subs          []SubView        `json:"subs"`
	Selected      string           `json:"selected"`     // server name, AutoNode for "Auto"
	AutoNow       string           `json:"auto_now"`     // with "Auto": the server it picked
	SelectedSub   string           `json:"selected_sub"` // its subscription ID
	Settings      SettingsView     `json:"settings"`
	Profiles      []config.Profile `json:"profiles"`
	ActiveProfile string           `json:"active_profile"`
	Language      string           `json:"language"`
	SocksURL      string           `json:"socks_url"`
	Autostart     bool             `json:"autostart"`
	DevNoTUN      bool             `json:"dev_no_tun"`
	KillSwitch    bool             `json:"kill_switch"`  // traffic outside the tunnel is blocked
	Reconnecting  bool             `json:"reconnecting"` // an automatic reconnect is scheduled
	// PendingServers: servers added since the core started; they join it
	// when picked or on the next reconnect.
	PendingServers bool `json:"pending_servers"`
	// PendingChange: the server in use changed in its subscription; the
	// connection keeps the old settings until a reconnect.
	PendingChange bool `json:"pending_change"`
	Notice        bool `json:"notice"`   // TakeNotice has something
	RetryIn       int  `json:"retry_in"` // seconds until it
	// MissingLists are geosite:/geoip: lists not downloaded yet; rules that
	// rely only on them are inactive until they arrive.
	MissingLists  []string   `json:"missing_lists"`
	Lists         ListsView  `json:"lists"`
	Warning       string     `json:"warning,omitempty"`
	WarningDetail string     `json:"warning_detail,omitempty"`
	Version       string     `json:"version"` // Hermes' own
	Update        UpdateView `json:"update"`
}

func errorInfo(err error) *ErrorInfo {
	if err == nil {
		return nil
	}
	var ce *core.ConfigError
	if errors.As(err, &ce) {
		return &ErrorInfo{Stage: string(ce.Stage), Path: ce.Path, Message: ce.Message, Hint: ce.Hint, Raw: ce.Raw}
	}
	return &ErrorInfo{Message: err.Error()}
}

func (s *Service) Status() Status {
	state, coreErr := s.mgr.State()
	s.mu.Lock()
	defer s.mu.Unlock()

	st := Status{
		State:        state,
		SocksURL:     s.settingsLocked().SocksURL(),
		Autostart:    s.autostart,
		DevNoTUN:     s.opts.DisableTUN,
		KillSwitch:   s.ksActive,
		Reconnecting: s.retryTimer != nil,
		Subs:         []SubView{},
		Settings: SettingsView{MTU: s.p.Settings.MTU, Stack: cmp.Or(s.p.Settings.Stack, "system"),
			VLESSCore:     cmp.Or(s.p.Settings.VLESSCore, "sing-box"),
			SubAutoUpdate: s.p.SubSettings.Auto(), SubMinutes: int(s.p.SubSettings.Interval() / time.Minute),
			SubDirect:    s.p.SubSettings.Direct,
			SubUserAgent: s.p.SubSettings.UserAgent, SubDefaultUA: subscription.UserAgent,
			SendDevice: !s.p.SubSettings.HideDevice, DeviceModel: s.p.SubSettings.DeviceModel,
			DeviceName: subscription.DeviceName(s.p.DeviceID), OwnDevice: s.p.SubSettings.OwnDevice,
			TZSync: s.p.TZSync, TZNow: s.tzNow, TZErr: s.tzLastErr, ProxyOnly: s.p.ProxyOnly,
			RegionSync: s.p.RegionSync, RegionNow: s.p.RegionSet, RegionErr: s.regionFail,
			LogFile: s.p.LogFile, RemoteDNS: s.p.Settings.RemoteDNS, DirectDNS: s.p.Settings.DirectDNS},
		Profiles:      cloneProfiles(s.p.Profiles),
		ActiveProfile: s.p.activeProfile().ID,
		Language:      s.p.Language,
		MissingLists:  []string{},
		Version:       version.Version,
		Update:        s.upd.view(),
	}
	switch {
	case s.binErr != nil:
		st.Error = errorInfo(s.binErr)
	case s.lastErr != nil:
		st.Error = errorInfo(s.lastErr)
	case state == core.StateFailed:
		st.Error = errorInfo(coreErr)
	}
	if s.bin != nil {
		st.CoreVersion = s.bin.Version
	}
	st.XrayVersion = s.xray.runningVersion()
	st.Lists = s.listsLocked()
	if state == core.StateRunning {
		st.MissingLists = append(st.MissingLists, s.missingLists...)
		if len(s.missingLists) > 0 && s.ruleSetErr != "" {
			st.Warning = i18n.F("Some routing rules are not active yet: could not download %s through the selected server. Will retry on server change or reconnect.",
				"Часть правил роутинга пока не работает: не удалось скачать списки %s через выбранный сервер. Попробую снова при смене сервера или переподключении.",
				strings.Join(s.missingLists, ", "))
			st.WarningDetail = s.ruleSetErr
		}
	}
	if state == core.StateRunning && s.fullSub == "" {
		if cs := s.p.chainSub(); cs != nil {
			for _, n := range cs.Result.Nodes {
				if _, ok := s.runTags[nodeKey(chainsID, n.Tag)]; !ok {
					st.PendingServers = true
				}
			}
		}
		for _, x := range s.p.Subs {
			if x.Result == nil || x.full() {
				continue
			}
			for _, n := range x.Result.Nodes {
				if _, ok := s.runTags[nodeKey(x.ID, n.Tag)]; !ok {
					st.PendingServers = true
				}
			}
		}
	}
	if state == core.StateRunning && s.fullSub == "" {
		if sub, tag := s.p.selection(); sub != nil && tag != AutoNode && s.runSelected == nodeKey(sub.ID, tag) {
			for _, n := range sub.Result.Nodes {
				if old, ok := s.runOutbounds[s.runSelected]; n.Tag == tag && ok && !bytes.Equal(old, s.p.fingerprint(sub.ID, n)) {
					st.PendingChange = true
				}
			}
		}
	}
	st.Notice = len(s.p.Moved) > 0
	if s.retryTimer != nil {
		st.RetryIn = max(0, int(time.Until(s.retryAt).Round(time.Second)/time.Second))
	}
	selSub, selTag := s.p.selection()
	if selSub != nil {
		st.Selected, st.SelectedSub = selTag, selSub.ID
		if selTag == AutoNode && state == core.StateRunning {
			st.AutoNow = s.autoNow
		}
	}
	for _, sub := range s.p.Subs {
		v := SubView{ID: sub.ID, Name: sub.Name, URL: sub.URL, Updated: sub.Updated, Info: sub.Info,
			Nodes: []NodeView{}, Selected: selSub != nil && selSub.ID == sub.ID, Manual: sub.ID == manualID,
			CanAuto: sub.canAuto()}
		if sub.DeviceID != "" {
			_, v.Device = s.p.SubSettings.Device("", sub.DeviceID)
		}
		if sub.Result != nil {
			v.Kind, v.Skipped = string(sub.Result.Kind), len(sub.Result.Skipped)
			for _, n := range sub.Result.Nodes {
				k := nodeKey(sub.ID, n.Tag)
				v.Nodes = append(v.Nodes, NodeView{Tag: n.Tag, Type: subscription.Label(n), Delay: s.delays[k], Country: s.p.Countries[k],
					Refused: s.refusals.Reason(k, n.Outbound)})
			}
		}
		st.Subs = append(st.Subs, v)
	}
	if len(s.p.Chains) > 0 {
		v := SubView{ID: chainsID, Name: i18n.T("Chains", "Цепочки"), Chain: true, Kind: string(subscription.KindLinks),
			Nodes: []NodeView{}, Selected: selSub != nil && selSub.ID == chainsID}
		for _, c := range s.p.chainViews() {
			k := nodeKey(chainsID, c.Name)
			n := NodeView{Tag: c.Name, Type: c.label(), Delay: s.delays[k], Country: s.p.Countries[k], Broken: c.broken(), Refused: s.refusedLocked(chainsID, c.Name)}
			for i, h := range c.Hops {
				hv := HopView{Sub: h.Sub, Tag: h.Tag, Country: s.p.Countries[nodeKey(h.Sub, h.Tag)]}
				if c.Nodes[i] != nil {
					hv.Type = subscription.Label(*c.Nodes[i])
				}
				n.Hops = append(n.Hops, hv)
			}
			if n.Country == "" && len(n.Hops) > 0 { // not tested yet: the last server's
				n.Country = n.Hops[len(n.Hops)-1].Country
			}
			v.Nodes = append(v.Nodes, n)
		}
		st.Subs = append(st.Subs, v)
	}
	s.p.sortGroups(st.Subs)
	return st
}

// TakeNotice returns what the user should be told once, or "".
func (s *Service) TakeNotice() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	text := subscription.MovedNotice(s.p.Moved)
	if text != "" {
		s.p.Moved = nil
		_ = s.st.save(s.p)
	}
	return text
}

func (s *Service) emitStatus() {
	st := s.Status()
	s.mu.Lock()
	emit := s.emit
	s.mu.Unlock()
	emit(EventStatus, st)
}

func (s *Service) onCoreState(state core.State, err error) {
	if err != nil {
		Logf("core: %s: %v", state, err)
	}
	if state == core.StateFailed || state == core.StateStopped {
		s.stopTraffic()
	}
	var ce *core.ConfigError
	if state == core.StateFailed && errors.As(err, &ce) && ce.Stage == core.StageRun {
		s.scheduleRetry() // the core died while connected: bring it back
	}
	s.emitStatus()
}

// settingsLocked applies development overrides to the persisted settings.
func (s *Service) settingsLocked() config.Settings {
	c := s.p.Settings
	c.Routing = cloneProfiles([]config.Profile{s.p.activeProfile()})[0].Routing()
	c.DisableTUN = s.noTUNLocked()
	c.TunName = s.tunNameLocked()
	if s.opts.MixedPort != 0 {
		c.MixedPort = s.opts.MixedPort
	}
	if s.opts.ClashPort != 0 {
		c.ClashPort = s.opts.ClashPort
	}
	if s.opts.PingPort != 0 {
		c.PingPort = s.opts.PingPort
	}
	if s.opts.DebugLog != "" {
		c.LogLevel, c.LogOutput = "debug", s.opts.DebugLog
	}
	return c
}

// cloneProfiles deep-copies profiles so callers can't share rule slices.
func cloneProfiles(ps []config.Profile) []config.Profile {
	b, _ := json.Marshal(ps)
	var out []config.Profile
	_ = json.Unmarshal(b, &out)
	for i := range out {
		if out[i].Rules == nil {
			out[i].Rules = []config.RouteRule{}
		}
	}
	return out
}

// ---- connect ----

func (s *Service) running() bool {
	st, _ := s.mgr.State()
	return st == core.StateRunning || st == core.StateStarting || st == core.StateChecking
}

// buildLocked returns the config to run and how to reach its Clash API.
func (s *Service) buildLocked() (cfg []byte, clashAddr, secret, group string, err error) {
	sub, tag := s.p.selection()
	if sub == nil {
		return nil, "", "", "", errNoSubscription()
	}
	if sub.full() {
		if s.noTUNLocked() {
			return nil, "", "", "", errors.New(i18n.T("a complete config from the subscription runs only in TUN mode", "полный конфиг из подписки работает только в режиме TUN"))
		}
		full, err := subscription.HardenFull(sub.Result.FullConfig)
		if err != nil {
			return nil, "", "", "", i18n.E("subscription config: %w", "конфиг из подписки: %w", err)
		}
		if err := config.Validate(full); err != nil {
			return nil, "", "", "", i18n.E("subscription config: %w", "конфиг из подписки: %w", err)
		}
		addr, sec := clashFromConfig(full)
		s.fullSub, s.runKeys, s.runTags, s.runOutbounds = sub.ID, nil, nil, nil
		s.runXray, s.runRules = nil, nil
		s.runSelected = nodeKey(sub.ID, tag)
		s.runFull = sub.Result.FullConfig // as stored: compared on refresh
		return full, addr, sec, "", nil
	}
	nodes, keys, groups, err := s.p.configNodes()
	if err != nil {
		return nil, "", "", "", err
	}
	nodes, xr, err := s.splitXrayLocked(nodes)
	if err != nil {
		return nil, "", "", "", err
	}
	s.runXray = xr
	tags := make(map[string]string, len(keys))
	for i, k := range keys {
		tags[k] = nodes[i].Tag
	}
	for _, x := range s.p.Subs {
		if x.canAuto() {
			tags[nodeKey(x.ID, AutoNode)] = autoTag(x.ID)
		}
	}
	s.autoNow = ""
	c := s.settingsLocked()
	c.Xray = xr
	c.AutoGroups = groups
	c.Selected = tags[nodeKey(sub.ID, tag)]
	s.runSelected = nodeKey(sub.ID, tag)
	c.ServerOutbound = func(r config.ServerRef) string { return tags[nodeKey(r.Sub, r.Tag)] }
	// Rules whose lists aren't downloaded yet are left out; afterConnect
	// fetches them through the running core and reconnects.
	dir := s.ruleSetDir()
	c.RuleSetDir = dir
	c.RuleSetAvailable = func(tag string) bool { return rulesets.Present(dir, tag) }
	s.missingLists = nil
	for _, rs := range c.Routing.RuleSets() {
		if !rulesets.Present(dir, rs.Tag) {
			s.missingLists = append(s.missingLists, rs.Tag)
		}
	}
	cfg, err = config.Build(c, nodes)
	if err != nil {
		return nil, "", "", "", err
	}
	s.fullSub, s.runKeys, s.runTags, s.runFull = "", keys, tags, nil
	s.runRules = s.ruleServersLocked()
	s.runOutbounds = s.p.outbounds()
	return cfg, fmt.Sprintf("127.0.0.1:%d", c.ClashPort), c.ClashSecret, "proxy-out", nil
}

func clashFromConfig(cfg []byte) (addr, secret string) {
	var c struct {
		Experimental struct {
			ClashAPI struct {
				Controller string `json:"external_controller"`
				Secret     string `json:"secret"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if json.Unmarshal(cfg, &c) != nil {
		return "", ""
	}
	addr = c.Experimental.ClashAPI.Controller
	if strings.HasPrefix(addr, ":") || strings.HasPrefix(addr, "0.0.0.0:") {
		addr = "127.0.0.1:" + addr[strings.LastIndexByte(addr, ':')+1:]
	}
	return addr, c.Experimental.ClashAPI.Secret
}

// Connect is the user's (or autostart's) connect: it replaces any pending
// automatic reconnect.
func (s *Service) Connect() error {
	s.cancelRetry()
	return s.connect()
}

func (s *Service) connect() error {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	if s.running() {
		return nil // an attempt that waited found the core running
	}
	t0 := time.Now()
	err := s.connectLocked()
	if err != nil {
		Logf("connect: failed after %s: %v", since(t0), err)
	} else {
		Logf("connect: running after %s", since(t0))
	}
	return err
}

func (s *Service) connectLocked() error {
	s.mu.Lock()
	if s.binErr != nil {
		err := s.binErr
		s.mu.Unlock()
		return err
	}
	if sub, _ := s.p.selection(); sub == nil {
		s.mu.Unlock()
		return errNoSubscription()
	}
	s.nextTunLocked()
	cfg, addr, secret, group, err := s.buildLocked()
	s.lastErr = err
	s.mu.Unlock()
	if err != nil {
		s.emitStatus()
		return err
	}

	// block traffic outside the tunnel before the core starts: no gap
	if err := s.enableKillSwitch(cfg); err != nil {
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		s.emitStatus()
		return err
	}
	s.mu.Lock()
	s.p.WasConnected = true // the intent: a failed start keeps the block
	_ = s.st.save(s.p)
	key := s.runSelected
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Xray first, when the picked server goes through it: the core's socks
	// outbound to it must find it listening
	s.stopXray()
	s.xray.clear()
	if err := s.syncXray(ctx, key); err != nil {
		s.stopXray()
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		s.emitStatus()
		return err
	}
	if err := s.mgr.Start(ctx, cfg); err != nil {
		s.stopXray()
		// The config passed the check, so the cause is usually passing:
		// right after logon the TUN adapter of the last session may still
		// exist, or the network isn't up. Keep trying, as after a crash.
		var ce *core.ConfigError
		if !errors.As(err, &ce) || ce.Stage != core.StageCheck {
			s.scheduleRetry()
			s.emitStatus()
		}
		return err // manager already reported the state
	}

	s.mu.Lock()
	if addr != "" {
		s.clash = clashapi.New(addr, secret)
	} else {
		s.clash = nil
	}
	s.group = group
	s.p.WasConnected = true
	saveErr := s.st.save(s.p)
	s.mu.Unlock()

	s.startTraffic()
	s.afterConnect()
	s.syncPlace()
	s.emitStatus()
	return saveErr
}

func (s *Service) Disconnect() error {
	Logf("disconnect")
	s.cancelRetry()
	s.stopTraffic()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := s.stopCore(ctx)
	s.stopXray()
	s.mgr.Reset() // a crashed core that wasn't restarted yet: now just "disconnected"
	ksErr := s.disableKillSwitch()
	if err := s.restoreTimeZone(); err != nil {
		s.tzErr(err)
	}
	if err := s.restoreRegion(); err != nil {
		s.regionErr(err)
	}
	s.mu.Lock()
	s.lastErr = ksErr
	s.p.WasConnected = false
	saveErr := s.st.save(s.p)
	s.mu.Unlock()
	s.emitStatus()
	return errors.Join(err, ksErr, saveErr)
}

// reconnect applies a new config if the core is running.
func (s *Service) reconnect() error {
	if !s.running() {
		s.emitStatus()
		return nil
	}
	s.stopTraffic()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := s.stopCore(ctx); err != nil {
		return err
	}
	s.stopXray()
	return s.Connect()
}

func (s *Service) startTraffic() {
	s.mu.Lock()
	c := s.clash
	if c == nil || s.cancelTraffic != nil {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelTraffic = cancel
	emit := s.emit
	s.mu.Unlock()

	go s.watchAuto(ctx, c)
	go s.watchRuleSets(ctx)
	go func() {
		for ctx.Err() == nil {
			_ = c.StreamTraffic(ctx, func(t clashapi.Traffic) { emit(EventTraffic, t) })
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}()
}

func (s *Service) stopTraffic() {
	s.mu.Lock()
	if s.cancelTraffic != nil {
		s.cancelTraffic()
		s.cancelTraffic = nil
	}
	s.mu.Unlock()
}

// ---- subscriptions ----

type ImportResult struct {
	SubID   string                 `json:"sub_id"`
	Name    string                 `json:"name"`
	Kind    string                 `json:"kind"`
	Nodes   int                    `json:"nodes"`
	Skipped []subscription.Skipped `json:"skipped"`
}

// ImportSubscription adds a subscription from a link or pasted content
// (links, base64, sing-box JSON). A link that is already added is refreshed.
func (s *Service) ImportSubscription(input string) (*ImportResult, error) {
	return s.importSubscription(input, "")
}

// ImportFile imports a file's content; fileName (without extension) names
// what has no name of its own: a WireGuard .conf, a pasted subscription.
func (s *Service) ImportFile(content, fileName string) (*ImportResult, error) {
	return s.importSubscription(content, fileName)
}

func (s *Service) importSubscription(input, fileName string) (*ImportResult, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, errors.New(i18n.T("paste a subscription link or its content", "вставьте ссылку на подписку или её содержимое"))
	}
	link, newLink, own, title, data := "", "", "", "", []byte(input)
	var info *subscription.UserInfo
	if isURL(input) {
		own = s.ownDevice(input)
		f, err := s.fetch(context.Background(), input, own)
		if err != nil {
			return nil, err
		}
		link, newLink, title, data, info = input, f.NewURL, f.Title, f.Data, f.Info
	}
	r, err := subscription.Parse(data)
	if err != nil {
		return nil, info.Explain(err)
	}
	if fileName != "" {
		for i, n := range r.Nodes { // "WireGuard <host>" is a made-up name
			if n.Type == "wireguard" && strings.HasPrefix(n.Tag, "WireGuard ") {
				if r.Nodes[i], err = subscription.WithTag(n, fileName); err != nil {
					return nil, err
				}
			}
		}
	}

	s.mu.Lock()
	if link == "" && r.Kind == subscription.KindLinks {
		m, err := s.addManualLocked(r)
		if err == nil {
			err = s.st.save(s.p)
		}
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return &ImportResult{SubID: manualID, Name: m.Name, Kind: string(r.Kind), Nodes: len(r.Nodes), Skipped: r.Skipped}, s.applyChange()
	}
	var sub *Sub
	if link != "" {
		sub = s.p.byLink(link)
		if sub == nil && newLink != "" { // the old link of one that moved
			sub = s.p.byLink(newLink)
		}
	}
	if sub == nil {
		name := subName("", link, len(s.p.Subs)+1)
		if link == "" && fileName != "" {
			name = fileName
		}
		s.p.Subs = append(s.p.Subs, Sub{ID: config.RandomSecret(8), Name: name, AutoName: true, URL: link, DeviceID: own})
		sub = &s.p.Subs[len(s.p.Subs)-1]
	}
	sub.applyTitle(title)
	s.p.moveSub(sub, newLink)
	sub.Info = info
	res, err := s.setSubResultLocked(sub, r)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return res, s.applyChange()
}

// SupportLink is where a subscription's service offers help; "" if nowhere.
func (s *Service) SupportLink(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub := s.p.sub(id); sub != nil && sub.Info != nil {
		return subscription.SupportLink(sub.Info.Support) // a backup may hold anything
	}
	return ""
}

// MessageLink is the link'th link of a service's message; "" if none.
func (s *Service) MessageLink(id string, link int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub := s.p.sub(id); sub != nil && sub.Info != nil && link >= 0 && link < len(sub.Info.Links) {
		return subscription.SupportLink(sub.Info.Links[link])
	}
	return ""
}

// RefreshSubscription downloads a subscription again, replacing its servers.
func (s *Service) RefreshSubscription(id string) error {
	s.mu.Lock()
	sub := s.p.sub(id)
	if sub == nil {
		s.mu.Unlock()
		return errNoSub(id)
	}
	link, own := sub.URL, sub.DeviceID
	s.mu.Unlock()
	if link == "" {
		return errors.New(i18n.T("the subscription was added without a link, nothing to refresh", "подписка добавлена без ссылки — обновлять нечего"))
	}
	f, err := s.fetch(context.Background(), link, own)
	if err != nil {
		return err
	}
	r, err := subscription.Parse(f.Data)
	if err != nil {
		return f.Info.Explain(err)
	}
	s.mu.Lock()
	if sub = s.p.sub(id); sub == nil { // deleted meanwhile
		s.mu.Unlock()
		return nil
	}
	sub.applyTitle(f.Title)
	if sub.URL == link {
		s.p.moveSub(sub, f.NewURL)
	}
	sub.Info = f.Info
	_, err = s.setSubResultLocked(sub, r)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	// the running connection stays as it is: new servers join when picked,
	// changes to the one in use apply on reconnect (Status.PendingChange)
	s.emitStatus()
	return nil
}

func (s *Service) setSubResultLocked(sub *Sub, r *subscription.Result) (*ImportResult, error) {
	if sub.Ordered && sub.Result != nil {
		r.Nodes = subscription.KeepOrder(sub.Result.Nodes, r.Nodes)
	}
	sub.Result, sub.Updated = r, time.Now()
	// the last ping stays with the servers that stay
	for k := range s.delays {
		if tag, ok := strings.CutPrefix(k, sub.ID+"\x00"); ok && !sub.has(tag) {
			delete(s.delays, k)
		}
	}
	s.lastErr = nil
	if err := s.st.save(s.p); err != nil {
		return nil, err
	}
	return &ImportResult{SubID: sub.ID, Name: sub.Name, Kind: string(r.Kind), Nodes: len(r.Nodes), Skipped: r.Skipped}, nil
}

func (s *Service) RenameSubscription(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New(i18n.T("the subscription needs a name", "у подписки должно быть название"))
	}
	if id == chainsID {
		return errors.New(i18n.T("chains are named after their servers", "цепочки называются по своим серверам"))
	}
	s.mu.Lock()
	sub := s.p.sub(id)
	if sub == nil {
		s.mu.Unlock()
		return errNoSub(id)
	}
	sub.Name, sub.AutoName = name, false
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	// the running config keeps its tags; renamed ones apply on the next start
	s.emitStatus()
	return nil
}

func (s *Service) DeleteSubscription(id string) error {
	s.mu.Lock()
	if id == chainsID { // "delete all" of the chains
		s.p.Chains = nil
		err := s.st.save(s.p)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		return s.applyChange()
	}
	if s.p.sub(id) == nil {
		s.mu.Unlock()
		return errNoSub(id)
	}
	s.p.Subs = slices.DeleteFunc(s.p.Subs, func(x Sub) bool { return x.ID == id })
	err := s.st.save(s.p)
	empty := len(s.p.Subs) == 0
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if empty {
		return s.Disconnect()
	}
	return s.applyChange()
}

func errNoSub(id string) error {
	return i18n.E("no subscription %q", "подписки %q нет", id)
}

func isURL(s string) bool {
	return !strings.ContainsAny(s, " \n") && (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://"))
}

// ---- nodes ----

// SelectNode makes a server active (and remembers it). Switching to or from
// a subscription that is a complete config restarts the core; otherwise the
// selector switches on the fly.
func (s *Service) SelectNode(subID, tag string) error {
	s.mu.Lock()
	sub := s.p.sub(subID)
	if sub == nil || !sub.has(tag) {
		s.mu.Unlock()
		return i18n.E("server %q is not in the subscription", "сервера %q нет в подписке", tag)
	}
	if why := s.refusedLocked(subID, tag); why != "" {
		s.mu.Unlock()
		return &config.RefusedError{Tag: tag, Reason: why}
	}
	s.p.SelectedSub, s.p.SelectedNode = subID, tag
	s.autoNow = ""
	err := s.st.save(s.p)
	c, group := s.clash, s.group
	liveTag, inConfig := s.runTags[nodeKey(subID, tag)]
	if s.fullSub != "" {
		liveTag, inConfig = tag, s.fullSub == subID
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !s.running() || c == nil {
		s.emitStatus()
		return nil
	}
	if !inConfig { // another config has to run
		return s.reconnect()
	}
	// Xray up before switching to a server that goes through it
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	key := nodeKey(subID, tag)
	if err := s.syncXrayUp(ctx, key); err != nil {
		s.emitStatus()
		return err
	}
	if group == "" {
		group, err = findSelector(c)
	}
	if err == nil {
		err = c.Select(context.Background(), group, liveTag)
	}
	s.mu.Lock()
	if err == nil {
		s.runSelected = key
	}
	pending := len(s.missingLists) > 0
	s.mu.Unlock()
	if err == nil {
		_ = s.syncXray(ctx, key) // and down when the new server doesn't need it
	}
	if err == nil && pending {
		s.afterConnect() // the new server may be able to fetch the rule-sets
	}
	if err == nil {
		s.syncPlace() // the new server may be elsewhere
	}
	s.emitStatus()
	return err
}

// findSelector picks the first user selector of a config taken as is.
func findSelector(c *clashapi.Client) (string, error) {
	all, err := c.Proxies(context.Background())
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(all))
	for name, p := range all {
		if p.Type == "Selector" && name != "GLOBAL" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", errors.New(i18n.T("the subscription config has no selector to switch servers", "в конфиге подписки нет selector — переключать сервер нечем"))
	}
	slices.Sort(names)
	return names[0], nil
}

// PingNodes measures all servers, keyed by nodeKey. An error with results:
// some servers couldn't be tested.
func (s *Service) PingNodes() (map[string]int, error) {
	var left error
	s.mu.Lock()
	p, err := s.pendingLocked()
	shared := err == nil && s.running() && config.SameWireGuard(p.nodes, s.runOutbounds)
	sub, tag := s.p.selection()
	moved := sub == nil || sub.full() || nodeKey(sub.ID, tag) != s.runSelected
	s.mu.Unlock()
	if err != nil {
		p, left = pending{}, newNotTested(err)
	}
	if shared && moved { // ping must not move the user to another server
		left = errors.New(i18n.T("new servers weren't tested: the server in use is gone from its subscription. Pick another one and ping again",
			"новые серверы не проверены: сервера, через который вы подключены, больше нет в подписке. Выберите другой и повторите пинг"))
		p = pending{}
	} else if shared {
		Logf("ping: reconnecting: a new server has the WireGuard key of a running one")
		if err := s.reconnect(); err != nil {
			return nil, err
		}
		p = pending{}
	}
	s.mu.Lock()
	c, group := s.clash, s.group
	keys, tags, fullSub := append([]string{}, s.runKeys...), s.runTags, s.fullSub
	var fullTags []string
	if sub := s.p.sub(fullSub); sub != nil && sub.Result != nil {
		for _, n := range sub.Result.Nodes {
			fullTags = append(fullTags, n.Tag)
		}
	}
	cfg := s.settingsLocked()
	s.mu.Unlock()
	if !s.running() || c == nil {
		return nil, errors.New(i18n.T("ping is measured through the core: connect first", "пинг измеряется через ядро — сначала подключитесь"))
	}

	// Xray up for the test when the picked server doesn't keep it running:
	// its servers would show no reply. Down again after, unless needed.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.mu.Lock()
	x := s.runXray
	s.mu.Unlock()
	s.xray.mu.Lock()
	xrayOff := s.xray.proc == nil
	s.xray.mu.Unlock()
	if x != nil && xrayOff && s.startXray(ctx, x) == nil {
		defer func() {
			s.mu.Lock()
			key := s.runSelected
			s.mu.Unlock()
			_ = s.syncXray(ctx, key)
		}()
	}

	// servers the core doesn't have: at the same time, by a core of their own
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
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := s.pingApart(ctx, p)
		fresh <- apart{res, err}
	}()

	byKey := map[string]int{}
	found := map[string]ping.Result{}
	if fullSub == "" && cfg.PingPort != 0 {
		order := make([]string, len(keys))
		for i, k := range keys {
			order[i] = tags[k]
		}
		s.mu.Lock()
		slow := ping.Slow(s.p.Countries, keys, order)
		s.mu.Unlock()
		res := ping.ViaInbound(cfg, order, slow)
		for _, k := range keys {
			byKey[k] = res[tags[k]].Delay
			found[k] = res[tags[k]]
		}
	} else {
		// a config taken as is has no ping inbound: use sing-box's own test
		var err error
		if group == "" {
			if group, err = findSelector(c); err != nil {
				return nil, err
			}
		}
		res, err := c.GroupDelay(context.Background(), group, config.URLTestURL, 5*time.Second)
		if err != nil {
			return nil, err
		}
		for _, t := range fullTags {
			byKey[nodeKey(fullSub, t)] = res[t]
		}
	}

	for k, old := range p.renamed {
		if r, ok := found[old]; ok {
			byKey[k], found[k] = r.Delay, r
		}
	}
	news := <-fresh
	if news.err != nil {
		Logf("ping: new servers: %v", news.err)
		left = newNotTested(news.err)
	}
	for k, r := range news.res {
		byKey[k], found[k] = r.Delay, r
	}

	s.mu.Lock()
	for k, d := range byKey {
		if d <= 0 {
			d = -1
		}
		s.delays[k] = d
	}
	if len(found) > 0 {
		s.p.Countries = s.p.liveCountries()
		for k, r := range found {
			r.Remember(s.p.Countries, k)
		}
		_ = s.st.save(s.p)
	}
	s.mu.Unlock()
	s.emitStatus()
	return byKey, left
}

// ---- settings ----

func (s *Service) SetMTU(mtu int) error {
	switch mtu {
	case 1280, 1400, 1500, 9000:
	default:
		return i18n.E("invalid MTU %d", "недопустимый MTU %d", mtu)
	}
	s.mu.Lock()
	s.p.Settings.MTU = mtu
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.reconnect()
}

// SetStack picks the TUN stack; the core restarts with it.
func (s *Service) SetStack(stack string) error {
	if !slices.Contains(config.Stacks, stack) {
		return i18n.E("unknown stack %q", "неизвестный стек %q", stack)
	}
	s.mu.Lock()
	s.p.Settings.Stack = stack
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.reconnect()
}

// SetVLESSCore picks the core for VLESS servers sing-box can run: "sing-box"
// or "xray". Those only Xray can run go through it either way.
func (s *Service) SetVLESSCore(core string) error {
	switch core {
	case "sing-box":
		core = ""
	case "xray":
	default:
		return i18n.E("unknown core %q", "неизвестное ядро %q", core)
	}
	s.mu.Lock()
	s.p.Settings.VLESSCore = core
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.reconnect()
}

// SetSubSettings changes how subscriptions are kept up to date.
func (s *Service) SetSubSettings(auto bool, minutes int, direct bool, userAgent string) error {
	if minutes < subscription.MinMinutes || minutes > subscription.MaxMinutes {
		return i18n.E("the interval is from %d minutes to 30 days", "интервал — от %d минут до 30 дней", subscription.MinMinutes)
	}
	userAgent = strings.TrimSpace(userAgent)
	if len(userAgent) > 200 || strings.ContainsAny(userAgent, "\r\n") {
		return errors.New(i18n.T("invalid User-Agent", "неверный User-Agent"))
	}
	s.mu.Lock()
	set := subscription.Settings{Minutes: minutes, Direct: direct, UserAgent: userAgent,
		HideDevice: s.p.SubSettings.HideDevice, DeviceModel: s.p.SubSettings.DeviceModel, OwnDevice: s.p.SubSettings.OwnDevice}
	if !auto {
		set.AutoUpdate = new(bool)
	}
	directChanged := set.Direct != s.p.SubSettings.Direct
	s.p.SubSettings = set
	err := s.st.save(s.p)
	ks := s.ksActive && directChanged
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if ks { // the kill switch lets Hermes itself out only for direct downloads
		if err := s.refreshKillSwitch(); err != nil {
			return err
		}
	}
	s.emitStatus()
	return nil
}

// SetDevice sets what panels are told about this device: whether its ID and
// name are sent, and the name ("": the made-up one).
func (s *Service) SetDevice(send bool, model string) error {
	model, err := subscription.CheckDeviceModel(model)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.p.SubSettings.HideDevice, s.p.SubSettings.DeviceModel = !send, model
	err = s.st.save(s.p)
	s.mu.Unlock()
	s.emitStatus()
	return err
}

// NewDeviceName gives the device another made-up name, "Amber Fox"
// (two words) or "river-54".
func (s *Service) NewDeviceName(twoWords bool) error {
	s.mu.Lock()
	send, old := !s.p.SubSettings.HideDevice, s.p.SubSettings.DeviceModel
	s.mu.Unlock()
	return s.SetDevice(send, subscription.NewDeviceName(twoWords, old))
}

// SetActiveProfile switches routing to another profile.
func (s *Service) SetActiveProfile(id string) error {
	s.mu.Lock()
	if !slices.ContainsFunc(s.p.Profiles, func(p config.Profile) bool { return p.ID == id }) {
		s.mu.Unlock()
		return i18n.E("no profile %q", "профиля %q нет", id)
	}
	s.p.ActiveProfile = id
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.reconnect()
}

// SaveProfile creates (empty ID) or replaces a profile and returns its ID.
// Changes to the active profile are applied right away.
func (s *Service) SaveProfile(p config.Profile) (string, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return "", errors.New(i18n.T("the profile needs a name", "у профиля должно быть название"))
	}
	if p.Rules == nil {
		p.Rules = []config.RouteRule{}
	}
	for i := range p.Rules {
		p.Rules[i] = normalizeRule(p.Rules[i])
	}
	if err := config.ValidateRouting(p.Routing()); err != nil {
		return "", err
	}
	s.mu.Lock()
	if p.ID == "" {
		p.ID = config.RandomSecret(8)
		s.p.Profiles = append(s.p.Profiles, p)
	} else {
		i := slices.IndexFunc(s.p.Profiles, func(x config.Profile) bool { return x.ID == p.ID })
		if i < 0 {
			s.mu.Unlock()
			return "", i18n.E("no profile %q", "профиля %q нет", p.ID)
		}
		s.p.Profiles[i] = p
	}
	active := s.p.activeProfile().ID == p.ID
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if active {
		return p.ID, s.reconnect()
	}
	s.emitStatus()
	return p.ID, nil
}

// DeleteProfile removes a profile; the last one can't be deleted. Deleting
// the active profile activates the first remaining one.
func (s *Service) DeleteProfile(id string) error {
	s.mu.Lock()
	if len(s.p.Profiles) <= 1 {
		s.mu.Unlock()
		return errors.New(i18n.T("the last profile can't be deleted", "последний профиль удалить нельзя"))
	}
	wasActive := s.p.activeProfile().ID == id
	s.p.Profiles = slices.DeleteFunc(s.p.Profiles, func(p config.Profile) bool { return p.ID == id })
	if wasActive {
		s.p.ActiveProfile = s.p.Profiles[0].ID
	}
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if wasActive {
		return s.reconnect()
	}
	s.emitStatus()
	return nil
}

// ProfileTemplates are starting points for a new profile.
func (s *Service) ProfileTemplates() []config.Profile { return config.DefaultProfiles() }

// SetLanguage switches the UI and message language ("en" or "ru").
func (s *Service) SetLanguage(lang string) error {
	if lang != i18n.RU {
		lang = i18n.EN
	}
	i18n.Set(lang)
	s.mu.Lock()
	s.p.Language = lang
	err := s.st.save(s.p)
	s.mu.Unlock()
	s.emitStatus()
	return err
}

// Language is the saved UI language; the GUI applies it at start.
func (s *Service) Language() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.p.Language
}

func normalizeRule(r config.RouteRule) config.RouteRule {
	clean := func(l []string) []string {
		var out []string
		for _, v := range l {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	r.Name = strings.TrimSpace(r.Name)
	r.Domains, r.IPs, r.Ports = clean(r.Domains), clean(r.IPs), clean(r.Ports)
	r.Processes, r.Protocols = clean(r.Processes), clean(r.Protocols)
	return r
}

// RegenerateSocksPassword issues a new password for the local proxy.
func (s *Service) RegenerateSocksPassword() error {
	s.mu.Lock()
	s.p.Settings.SocksPassword = config.RandomSecret(12)
	err := s.st.save(s.p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.reconnect()
}

func (s *Service) SetAutostart(enable bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	err = setAutostart(exe, enable)
	auto := autostartEnabled()
	s.mu.Lock()
	s.autostart = auto
	s.mu.Unlock()
	s.emitStatus()
	return err
}

// ---- diagnostics ----

func (s *Service) Connections() (*clashapi.Connections, error) {
	s.mu.Lock()
	c := s.clash
	s.mu.Unlock()
	if !s.running() || c == nil {
		return &clashapi.Connections{Connections: []clashapi.Connection{}}, nil
	}
	return c.Connections(context.Background())
}

func (s *Service) CloseConnection(id string) error {
	s.mu.Lock()
	c := s.clash
	s.mu.Unlock()
	if c == nil {
		return nil
	}
	if id == "" {
		return c.CloseAllConnections(context.Background())
	}
	return c.CloseConnection(context.Background(), id)
}

// AppLogs is Hermes' own journal (LogLines).
func (s *Service) AppLogs() []string { return LogLines() }

// SetLogFile turns writing the journal to data\hermes.log on or off.
func (s *Service) SetLogFile(on bool) error {
	s.mu.Lock()
	s.p.LogFile = on
	err := s.st.save(s.p)
	s.mu.Unlock()
	SetLogFile(on)
	s.emitStatus()
	return err
}

func (s *Service) Logs() []string { return append(s.mgr.Logs(500), s.xray.lines()...) }

func errNoSubscription() error {
	return errors.New(i18n.T("import a subscription first", "сначала импортируйте подписку"))
}

// retryDelays grow up to 30 s and stay there until the core is back or the
// user disconnects.
var retryDelays = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}

// scheduleRetry restarts the core after it died or failed to start while
// the user was connected. The kill switch stays on meanwhile.
func (s *Service) scheduleRetry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.p.WasConnected || s.retryTimer != nil {
		return
	}
	d := retryDelays[min(s.retryAttempt, len(retryDelays)-1)]
	s.retryAttempt++
	Logf("retry: attempt %d in %s", s.retryAttempt, d)
	s.retryAt = time.Now().Add(d)
	s.retryTimer = time.AfterFunc(d, func() {
		s.mu.Lock()
		s.retryTimer = nil
		s.mu.Unlock()
		if s.running() {
			return // the user connected meanwhile
		}
		if err := s.connect(); err != nil {
			s.scheduleRetry()
			s.emitStatus()
			return
		}
		s.mu.Lock()
		s.retryAttempt = 0
		s.mu.Unlock()
		s.emitStatus()
	})
}

func (s *Service) cancelRetry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retryTimer != nil {
		s.retryTimer.Stop()
		s.retryTimer = nil
	}
	s.retryAttempt = 0
}

// Reconnect restarts the running connection (to apply a changed server).
func (s *Service) Reconnect() error { return s.reconnect() }

// ReconnectNow skips the wait of an automatic reconnect.
func (s *Service) ReconnectNow() error {
	s.cancelRetry()
	return s.Connect()
}
