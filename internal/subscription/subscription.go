package subscription

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	neturl "net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"hermes/internal/i18n"
	"hermes/internal/version"
)

type Kind string

const (
	KindLinks      Kind = "links"       // share links (plain or base64): outbounds go into the template
	KindOutbounds  Kind = "outbounds"   // sing-box JSON with outbounds only: into the template
	KindFullConfig Kind = "full-config" // complete sing-box config: run as is
)

// Node is one proxy server, ready to be inserted into the template.
type Node struct {
	Tag      string          `json:"tag"`
	Type     string          `json:"type"`
	Outbound json.RawMessage `json:"outbound"`
	Warnings []string        `json:"warnings,omitempty"`
	// Link: the share link it came from, to hand it on ("" for servers of a
	// JSON subscription)
	Link string `json:"link,omitempty"`
}

// ShareLink is the server's link named after its tag now; "" without one.
func (n Node) ShareLink() string {
	if n.Link == "" {
		return ""
	}
	link, _, _ := strings.Cut(n.Link, "#")
	if l := strings.ToLower(link); strings.HasPrefix(l, "vmess://") && !strings.Contains(l, "@") {
		return n.Link // v2rayN's base64 JSON: the name is inside
	}
	return link + "#" + neturl.PathEscape(n.Tag)
}

type Skipped struct {
	Line   string `json:"line"`
	Reason string `json:"reason"`
}

type Result struct {
	Kind       Kind            `json:"kind"`
	Nodes      []Node          `json:"nodes"`
	FullConfig json.RawMessage `json:"full_config,omitempty"`
	Skipped    []Skipped       `json:"skipped,omitempty"`
}

// ReservedTags are used by the template; nodes with these tags are renamed.
var ReservedTags = map[string]bool{
	"proxy-out": true, "auto": true, "direct": true, "dns-remote": true, "dns-local": true,
	"tun-in": true, "mixed-in": true,
}

// Group and service outbounds are never treated as nodes.
var nonProxyTypes = map[string]bool{
	"direct": true, "block": true, "dns": true, "selector": true, "urltest": true,
}

// Parse detects the subscription format and extracts nodes.
func Parse(data []byte) (*Result, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if len(data) == 0 {
		return nil, errors.New(i18n.T("the subscription is empty", "подписка пустая"))
	}
	if isWGConf(string(data)) {
		return parseWGConf(string(data))
	}
	if data[0] == '{' || data[0] == '[' {
		return parseJSON(data)
	}
	if !bytes.Contains(data, []byte("://")) {
		decoded, err := decodeBase64(data)
		if err != nil {
			return nil, errors.New(i18n.T("unrecognized subscription: not JSON, links or base64", "подписка не распознана: это не JSON, не ссылки и не base64"))
		}
		data = bytes.TrimSpace(decoded)
		if len(data) > 0 && (data[0] == '{' || data[0] == '[') {
			return parseJSON(data)
		}
	}
	return parseLinks(string(data))
}

func decodeBase64(data []byte) ([]byte, error) {
	s := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', ' ', '\t':
			return -1
		}
		return r
	}, string(data))
	s = strings.TrimRight(s, "=")
	if strings.ContainsAny(s, "-_") {
		return base64.RawURLEncoding.DecodeString(s)
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func parseLinks(text string) (*Result, error) {
	r := &Result{Kind: KindLinks}
	tags := newTagSet()
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		if s := strings.ToLower(line); strings.HasPrefix(s, "wireguard://") || strings.HasPrefix(s, "wg://") {
			l, err := splitLink(line)
			var e *wgEndpoint
			if err == nil {
				e, err = parseWireGuardLink(l)
			}
			var n Node
			if err == nil {
				n, err = e.node(tags, nil)
			}
			if err != nil {
				r.Skipped = append(r.Skipped, Skipped{Line: redact(line), Reason: err.Error()})
				continue
			}
			n.Link = line
			r.Nodes = append(r.Nodes, n)
			continue
		}
		o, warns, err := ParseLink(line)
		if err != nil {
			r.Skipped = append(r.Skipped, Skipped{Line: redact(line), Reason: err.Error()})
			continue
		}
		o.Tag = tags.unique(o.Tag)
		raw, err := json.Marshal(o)
		if err != nil {
			return nil, err
		}
		r.Nodes = append(r.Nodes, Node{Tag: o.Tag, Type: o.Type, Outbound: raw, Warnings: warns, Link: line})
	}
	if len(r.Nodes) == 0 {
		if len(r.Skipped) > 0 {
			return nil, i18n.E("no supported servers in the subscription (first error: %s)", "в подписке нет поддерживаемых серверов (первая ошибка: %s)", r.Skipped[0].Reason)
		}
		return nil, errors.New(i18n.T("no servers in the subscription", "в подписке нет серверов"))
	}
	return r, nil
}

func parseJSON(data []byte) (*Result, error) {
	var outbounds, endpoints []json.RawMessage
	r := &Result{Kind: KindOutbounds}
	if data[0] == '[' {
		if err := json.Unmarshal(data, &outbounds); err != nil {
			return nil, i18n.E("subscription JSON: %w", "JSON подписки: %w", err)
		}
	} else {
		var top map[string]json.RawMessage
		if err := json.Unmarshal(data, &top); err != nil {
			return nil, i18n.E("subscription JSON: %w", "JSON подписки: %w", err)
		}
		if raw, ok := top["outbounds"]; ok {
			if err := json.Unmarshal(raw, &outbounds); err != nil {
				return nil, i18n.E("subscription JSON, outbounds: %w", "JSON подписки, outbounds: %w", err)
			}
		}
		if raw, ok := top["endpoints"]; ok {
			_ = json.Unmarshal(raw, &endpoints)
		}
		_, hasInbounds := top["inbounds"]
		_, hasRoute := top["route"]
		if hasInbounds || hasRoute {
			clean, removed, err := sanitizeFull(data)
			if err != nil {
				return nil, err
			}
			r.Kind = KindFullConfig
			r.FullConfig = clean
			r.Skipped = append(r.Skipped, removed...)
			if err := json.Unmarshal(clean, &top); err == nil {
				outbounds = nil
				_ = json.Unmarshal(top["outbounds"], &outbounds)
			}
		}
	}

	tags := newTagSet()
	for i, raw := range outbounds {
		var head struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		}
		if err := json.Unmarshal(raw, &head); err != nil || head.Type == "" {
			r.Skipped = append(r.Skipped, Skipped{Line: fmt.Sprintf("outbounds[%d]", i), Reason: i18n.T("no type field", "нет поля type")})
			continue
		}
		if nonProxyTypes[head.Type] {
			continue
		}
		if r.Kind == KindFullConfig {
			// run as is: keep tags untouched, nodes are only for display
			r.Nodes = append(r.Nodes, Node{Tag: head.Tag, Type: head.Type, Outbound: raw})
			continue
		}
		if !allowedTypes[head.Type] {
			r.Skipped = append(r.Skipped, Skipped{Line: fmt.Sprintf("outbounds[%d] %s", i, head.Type),
				Reason: i18n.F("outbound type %q is not allowed", "тип outbound %q не разрешён", head.Type)})
			continue
		}
		clean, stripped, err := stripPaths(raw)
		if err != nil {
			r.Skipped = append(r.Skipped, Skipped{Line: fmt.Sprintf("outbounds[%d]", i), Reason: err.Error()})
			continue
		}
		var warns []string
		for _, f := range stripped {
			warns = append(warns, i18n.F("field %s removed: file paths are not allowed", "поле %s удалено: пути к файлам запрещены", f))
		}
		tag := head.Tag
		if tag == "" {
			tag = fmt.Sprintf("%s-%d", head.Type, i+1)
		}
		tag = tags.unique(tag)
		if tag != head.Tag {
			if clean, err = setField(clean, "tag", tag); err != nil {
				return nil, err
			}
		}
		r.Nodes = append(r.Nodes, Node{Tag: tag, Type: head.Type, Outbound: clean, Warnings: warns})
	}
	// WireGuard endpoints (a complete config runs them as they are)
	for i, raw := range endpoints {
		if r.Kind == KindFullConfig {
			break
		}
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(raw, &head)
		if head.Type != "wireguard" {
			r.Skipped = append(r.Skipped, Skipped{Line: fmt.Sprintf("endpoints[%d] %s", i, head.Type),
				Reason: i18n.F("endpoint type %q is not supported", "тип endpoint %q не поддерживается", head.Type)})
			continue
		}
		e, err := wgFromJSON(raw)
		var n Node
		if err == nil {
			n, err = e.node(tags, nil)
		}
		if err != nil {
			r.Skipped = append(r.Skipped, Skipped{Line: fmt.Sprintf("endpoints[%d]", i), Reason: err.Error()})
			continue
		}
		r.Nodes = append(r.Nodes, n)
	}
	if len(r.Nodes) == 0 && r.Kind != KindFullConfig {
		return nil, errors.New(i18n.T("no proxy servers in the subscription JSON", "в JSON подписки нет прокси-серверов"))
	}
	return r, nil
}

// allowedTypes are the proxy protocols a JSON subscription may bring into
// our config. The core runs as administrator, and some outbound types reach
// outside the network: "tor" launches executable_path with extra_args,
// "naive" loads libcronet.dll from the exe folder or PATH, "ssh" reads
// private_key_path. Anything not listed is skipped.
var allowedTypes = map[string]bool{
	"hysteria2": true, "hysteria": true, "vless": true, "vmess": true, "trojan": true,
	"shadowsocks": true, "tuic": true, "anytls": true, "shadowtls": true, "socks": true, "http": true,
}

// stripPaths removes every field ending in "_path" at any depth
// (tls.certificate_path, tls.ech.config_path, …): a subscription must not
// make the core read local files. Returns the removed field paths.
func stripPaths(raw json.RawMessage) (json.RawMessage, []string, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, nil, err
	}
	var removed []string
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if strings.HasSuffix(k, "_path") {
					delete(x, k)
					removed = append(removed, prefix+k)
					continue
				}
				walk(prefix+k+".", val)
			}
		case []any:
			for i, val := range x {
				walk(fmt.Sprintf("%s%d.", prefix, i), val)
			}
		}
	}
	walk("", v)
	if len(removed) == 0 {
		return raw, nil, nil
	}
	slices.Sort(removed)
	out, err := json.Marshal(v)
	return out, removed, err
}

// launchingTypes can start programs or load libraries on this machine:
// "tor" runs executable_path (and even a genuine tor.exe runs any program
// through torrc's ClientTransportPlugin exec), "naive" loads libcronet.dll
// from the exe folder or PATH. A full config from a subscription runs as is,
// except that these are cut out.
var launchingTypes = map[string]bool{"tor": true, "naive": true}

// sanitizeFull removes launching outbounds from a complete config and drops
// their tags from groups. A config whose routing still needs them (final,
// a rule, a detour) is refused as a whole.
func sanitizeFull(data []byte) (json.RawMessage, []Skipped, error) {
	var cfg map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return nil, nil, i18n.E("subscription JSON: %w", "JSON подписки: %w", err)
	}
	outs, _ := cfg["outbounds"].([]any)
	removed := map[string]bool{}
	var skipped []Skipped
	kept := outs[:0]
	for i, o := range outs {
		m, _ := o.(map[string]any)
		typ, _ := m["type"].(string)
		if launchingTypes[typ] {
			tag, _ := m["tag"].(string)
			removed[tag] = true
			skipped = append(skipped, Skipped{Line: fmt.Sprintf("outbounds[%d] %s %q", i, typ, tag),
				Reason: i18n.F("outbound type %q can start programs on this computer and was removed",
					"outbound типа %q может запускать программы на этом компьютере и удалён", typ)})
			continue
		}
		kept = append(kept, o)
	}
	cfg["outbounds"] = kept

	refused := func(where, tag string) error {
		return i18n.E("the subscription config needs the removed outbound %q (%s): refused",
			"конфиг подписки использует удалённый outbound %q (%s) — отклонён", tag, where)
	}
	for _, o := range kept {
		m, _ := o.(map[string]any)
		if list, ok := m["outbounds"].([]any); ok {
			var left []any
			for _, t := range list {
				if s, _ := t.(string); !removed[s] {
					left = append(left, t)
				}
			}
			m["outbounds"] = left
		}
		if d, _ := m["default"].(string); removed[d] {
			delete(m, "default")
		}
		if d, _ := m["detour"].(string); removed[d] {
			return nil, nil, refused("detour", d)
		}
	}
	route, _ := cfg["route"].(map[string]any)
	if f, _ := route["final"].(string); removed[f] {
		return nil, nil, refused("route.final", f)
	}
	var check func(rules []any) error
	check = func(rules []any) error {
		for _, r := range rules {
			m, _ := r.(map[string]any)
			if o, _ := m["outbound"].(string); removed[o] {
				return refused("route.rules", o)
			}
			if sub, ok := m["rules"].([]any); ok {
				if err := check(sub); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if rules, ok := route["rules"].([]any); ok {
		if err := check(rules); err != nil {
			return nil, nil, err
		}
	}
	skipped = append(skipped, harden(cfg)...)
	if len(skipped) == 0 {
		return data, nil, nil // untouched, as it came
	}
	out, err := json.Marshal(cfg)
	return out, skipped, err
}

// HardenFull applies harden to a stored full config before it runs (configs
// saved by older versions were not hardened).
func HardenFull(raw json.RawMessage) (json.RawMessage, error) {
	var cfg map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	harden(cfg)
	return json.Marshal(cfg)
}

// harden cuts what a full config from a subscription must not do to the
// computer it runs on as administrator: read or write local files (any
// *_path or *_directory field, log.output, cache_file.path, local
// rule-sets, the Clash API's web UI, which is downloaded and unpacked into
// a folder), open listeners to the network (inbounds and the Clash API
// move to 127.0.0.1; services and the V2Ray API go). Returns what changed.
func harden(cfg map[string]any) []Skipped {
	var out []Skipped
	note := func(where, en, ru string) {
		out = append(out, Skipped{Line: where, Reason: i18n.T(en, ru)})
	}
	const files = "can read or write files on this computer: removed"
	const filesRu = "может читать или писать файлы на этом компьютере — удалено"

	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if strings.HasSuffix(k, "_path") || strings.HasSuffix(k, "_directory") {
					delete(x, k)
					note(prefix+k, files, filesRu)
					continue
				}
				walk(prefix+k+".", val)
			}
		case []any:
			for i, val := range x {
				walk(fmt.Sprintf("%s%d.", prefix, i), val)
			}
		}
	}
	walk("", cfg)

	if log, ok := cfg["log"].(map[string]any); ok {
		if _, ok := log["output"]; ok {
			delete(log, "output")
			note("log.output", files, filesRu)
		}
	}
	for _, k := range []string{"services"} {
		if _, ok := cfg[k]; ok {
			delete(cfg, k)
			note(k, "opens servers on this computer: removed", "открывает серверы на этом компьютере — удалено")
		}
	}
	if exp, ok := cfg["experimental"].(map[string]any); ok {
		if cache, ok := exp["cache_file"].(map[string]any); ok {
			if _, ok := cache["path"]; ok {
				delete(cache, "path")
				note("experimental.cache_file.path", files, filesRu)
			}
		}
		if _, ok := exp["v2ray_api"]; ok {
			delete(exp, "v2ray_api")
			note("experimental.v2ray_api", "opens a server on this computer: removed", "открывает сервер на этом компьютере — удалено")
		}
		if api, ok := exp["clash_api"].(map[string]any); ok {
			for _, k := range []string{"external_ui", "external_ui_download_url", "external_ui_download_detour"} {
				if _, ok := api[k]; ok {
					delete(api, k)
					note("experimental.clash_api."+k, files, filesRu)
				}
			}
			if c, _ := api["external_controller"].(string); c != "" {
				if l := loopback(c); l != c {
					api["external_controller"] = l
					note("experimental.clash_api.external_controller", "moved to 127.0.0.1", "перенесён на 127.0.0.1")
				}
			}
		}
	}
	if inbounds, ok := cfg["inbounds"].([]any); ok {
		for i, in := range inbounds {
			m, _ := in.(map[string]any)
			if t, _ := m["type"].(string); m == nil || t == "tun" {
				continue
			}
			l, _ := m["listen"].(string)
			if l != "127.0.0.1" && l != "::1" && l != "localhost" {
				m["listen"] = "127.0.0.1"
				note(fmt.Sprintf("inbounds[%d].listen", i), "moved to 127.0.0.1: not reachable from the network",
					"перенесён на 127.0.0.1 — из сети недоступен")
			}
		}
	}
	if route, ok := cfg["route"].(map[string]any); ok {
		if sets, ok := route["rule_set"].([]any); ok {
			kept := sets[:0]
			for i, rs := range sets {
				m, _ := rs.(map[string]any)
				if t, _ := m["type"].(string); t == "local" {
					note(fmt.Sprintf("route.rule_set[%d]", i), files, filesRu)
					continue
				}
				kept = append(kept, rs)
			}
			route["rule_set"] = kept
		}
	}
	return out
}

// loopback keeps a listen address's port on 127.0.0.1.
func loopback(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "127.0.0.1:9090"
	}
	if host == "127.0.0.1" || host == "::1" || host == "localhost" {
		return addr
	}
	return net.JoinHostPort("127.0.0.1", port)
}

// setField sets a top-level key of a JSON object, keeping other fields intact.
func setField(raw json.RawMessage, key string, value any) (json.RawMessage, error) {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	m[key] = value
	return json.Marshal(m)
}

type tagSet map[string]bool

func newTagSet() tagSet { return tagSet{} }

func (s tagSet) unique(tag string) string {
	base := tag
	if ReservedTags[base] {
		base += " (server)"
	}
	t := base
	for i := 2; s[t]; i++ {
		t = fmt.Sprintf("%s %d", base, i)
	}
	s[t] = true
	return t
}

// redact hides credentials of a link that is shown back in the UI.
func redact(line string) string {
	scheme, rest, ok := strings.Cut(line, "://")
	if !ok {
		return truncate(line)
	}
	if i := strings.LastIndexByte(strings.SplitN(rest, "?", 2)[0], '@'); i >= 0 {
		rest = "***" + rest[i:]
	} else if !strings.Contains(rest, ":") {
		return scheme + "://***" // all of it base64 (vmess, legacy ss): it holds the keys
	}
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		rest = rest[:i]
	}
	return scheme + "://" + rest
}

// UserAgent is sent when fetching subscriptions. Panels choose the response
// format by it; a neutral value gets the base64 link list.
const UserAgent = "Hermes/" + version.Version

// Fetched is a downloaded subscription.
type Fetched struct {
	Data  []byte
	Title string // from the Profile-Title header (Marzban, 3x-ui…); may be empty
	// Info is the traffic and expiry from the Subscription-Userinfo header,
	// the service's message and support link; nil when the panel sends none.
	Info *UserInfo
	// NewURL: the address the panel moved to (New-Url), checked; else "".
	NewURL string
}

// UserInfo: bytes used and allowed, and when the subscription ends.
// Zero Total means unlimited traffic, zero Expire no end date.
type UserInfo struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"` // Unix seconds
	// what the service tells its users (news.go)
	Message string `json:"message,omitempty"`
	Support string `json:"support,omitempty"` // https link
	// Links: the message's https links, as written in it; one that isn't in
	// the text (Announce-Url) comes first.
	Links []string `json:"links,omitempty"`
}

// parseUserInfo reads "upload=1; download=2; total=3; expire=4".
func parseUserInfo(h string) *UserInfo {
	var u UserInfo
	found := false
	for _, part := range strings.Split(h, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		// some panels send floats ("1.5e+10")
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || f < 0 || f > 1<<62 {
			continue
		}
		n := int64(f)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			u.Upload = n
		case "download":
			u.Download = n
		case "total":
			u.Total = n
		case "expire":
			u.Expire = n
		default:
			continue
		}
		found = true
	}
	if !found {
		return nil
	}
	return &u
}

// Fetch downloads a subscription.
func Fetch(ctx context.Context, url string) (*Fetched, error) {
	return FetchWith(ctx, url, FetchOptions{})
}

// FetchWith downloads a subscription with another User-Agent or dialer.
func FetchWith(ctx context.Context, url string, o FetchOptions) (*Fetched, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, i18n.E("invalid subscription link: %w", "неверная ссылка на подписку: %w", err)
	}
	if req.URL.Scheme != "https" {
		return nil, errHTTPS()
	}
	req.Header.Set("User-Agent", cmpOr(strings.TrimSpace(o.UserAgent), UserAgent))
	if o.DeviceID != "" {
		req.Header.Set("X-Hwid", o.DeviceID)
		if o.DeviceModel != "" {
			req.Header.Set("X-Device-Model", o.DeviceModel)
		}
	}
	client := httpsOnly
	if o.Dial != nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy, tr.DialContext = nil, o.Dial
		client = &http.Client{CheckRedirect: httpsOnly.CheckRedirect, Transport: tr}
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *neturl.Error
		if errors.As(err, &ue) { // its text has the whole link, a key
			err = ue.Err
		}
		return nil, i18n.E("could not download the subscription: %w", "не удалось скачать подписку: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, addNews(nil, resp.Header).Explain(
			i18n.E("the subscription server replied %s", "сервер подписки ответил %s", resp.Status))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	return &Fetched{Data: data, Title: subscriptionTitle(resp.Header, url),
		Info:   addNews(parseUserInfo(resp.Header.Get("Subscription-Userinfo")), resp.Header),
		NewURL: newURL(resp.Header.Get("New-Url"), url)}, nil
}

// subscriptionTitle looks where clients like Hiddify look: the Profile-Title
// header, the Content-Disposition file name, then the link's #fragment.
func subscriptionTitle(h http.Header, link string) string {
	if t := profileTitle(h.Get("Profile-Title")); t != "" {
		return t
	}
	if _, params, err := mime.ParseMediaType(h.Get("Content-Disposition")); err == nil {
		name := params["filename"] // mime decodes filename*=UTF-8''… into this too
		for _, ext := range []string{".txt", ".yaml", ".yml", ".json", ".conf"} {
			name = strings.TrimSuffix(name, ext)
		}
		if t := profileTitle(name); t != "" {
			return t
		}
	}
	if _, frag, ok := strings.Cut(link, "#"); ok {
		if f, err := neturl.PathUnescape(frag); err == nil {
			return profileTitle(f)
		}
	}
	return ""
}

// httpsOnly refuses redirects to plain HTTP: over HTTP anyone on the path
// could swap the servers and send all traffic through their own.
var httpsOnly = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errHTTPS()
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}}

// TrustTestServer makes Fetch accept an httptest TLS server's certificate.
// Tests only; returns a function restoring the default.
func TrustTestServer(rt http.RoundTripper) (restore func()) {
	old := httpsOnly.Transport
	httpsOnly.Transport = rt
	return func() { httpsOnly.Transport = old }
}

func errHTTPS() error {
	return errors.New(i18n.T("only https:// subscription links are supported", "поддерживаются только ссылки https://"))
}

// profileTitle decodes "Name" or "base64:TmFtZQ==".
func profileTitle(h string) string {
	h = strings.TrimSpace(h)
	if b64, ok := strings.CutPrefix(h, "base64:"); ok {
		if b, err := decodeBase64([]byte(b64)); err == nil {
			h = string(b)
		} else {
			return ""
		}
	}
	if len([]rune(h)) > 60 {
		h = string([]rune(h)[:60])
	}
	return strings.TrimSpace(h)
}

// WithTag returns the node renamed to tag (the outbound's tag included).
func WithTag(n Node, tag string) (Node, error) {
	if n.Tag == tag {
		return n, nil
	}
	raw, err := setField(n.Outbound, "tag", tag)
	if err != nil {
		return n, err
	}
	n.Tag, n.Outbound = tag, raw
	return n, nil
}

// Edited is the server of a link edited by hand, put in place of the one
// tagged tag among nodes: one link only; a name taken by another server of
// nodes gets a number.
func Edited(nodes []Node, tag, link string) (Node, error) {
	link = strings.TrimSpace(link)
	if link == "" || strings.ContainsAny(link, "\r\n") {
		return Node{}, errors.New(i18n.T("paste one server link", "вставьте одну ссылку на сервер"))
	}
	r, err := parseLinks(link)
	if err != nil {
		if _, _, e := ParseLink(link); e != nil {
			err = e // the reason, not "no servers in the subscription"
		}
		return Node{}, err
	}
	n := r.Nodes[0]
	taken := map[string]bool{}
	for _, o := range nodes {
		if o.Tag != tag {
			taken[o.Tag] = true
		}
	}
	name := n.Tag
	for i := 2; taken[name]; i++ {
		name = n.Tag + " " + strconv.Itoa(i)
	}
	return WithTag(n, name)
}

// KeepOrder sorts the servers of a refreshed subscription in the order the
// user gave the old ones: servers it had stay where they were, new ones go
// to the end in the subscription's order.
func KeepOrder(old, fresh []Node) []Node {
	pos := map[string]int{}
	for i, n := range old {
		pos[n.Tag] = i
	}
	out := make([]Node, 0, len(fresh))
	var added []Node
	for _, n := range fresh {
		if _, ok := pos[n.Tag]; ok {
			out = append(out, n)
		} else {
			added = append(added, n)
		}
	}
	slices.SortStableFunc(out, func(a, b Node) int { return pos[a.Tag] - pos[b.Tag] })
	return append(out, added...)
}

// Reordered is nodes in the order of tags, which must name each of them
// once.
func Reordered(nodes []Node, tags []string) ([]Node, error) {
	if len(tags) != len(nodes) {
		return nil, errors.New(i18n.T("the server list changed meanwhile", "список серверов успел измениться"))
	}
	by := map[string]Node{}
	for _, n := range nodes {
		by[n.Tag] = n
	}
	out := make([]Node, 0, len(nodes))
	for _, t := range tags {
		n, ok := by[t]
		if !ok {
			return nil, errors.New(i18n.T("the server list changed meanwhile", "список серверов успел измениться"))
		}
		delete(by, t)
		out = append(out, n)
	}
	return out, nil
}
