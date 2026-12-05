package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"hermes/internal/i18n"
)

// Routing is the user's rule list (the "Роутинг" tab), v2rayN style.
// Rules are checked top to bottom; the first match wins; unmatched traffic
// goes through the proxy. LAN addresses always go direct.
type Routing struct {
	Enabled bool `json:"enabled"`
	// RemoteDNSForAll resolves domains of direct rules through the proxy too.
	// Off: they use the system DNS, which gives nearby CDN addresses.
	RemoteDNSForAll bool        `json:"remote_dns_for_all"`
	Rules           []RouteRule `json:"rules"`
}

type Action string

const (
	ActionProxy  Action = "proxy"
	ActionDirect Action = "direct"
	ActionBlock  Action = "block"
	// ActionServer sends the traffic through one server or chain (Server),
	// whichever is picked for the rest; it is blocked while that server is
	// gone (removed from its subscription, renamed).
	ActionServer Action = "server"
)

// ServerRef names a server as the app keeps it: its subscription (or
// "chains") and its name there.
type ServerRef struct {
	Sub string `json:"sub"`
	Tag string `json:"tag"`
}

// RouteRule matches when (any domain OR any IP) AND port AND process AND
// protocol AND network — each group only if it is filled in.
type RouteRule struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Action  Action `json:"action"`
	// Server: where ActionServer sends the traffic
	Server *ServerRef `json:"server,omitempty"`
	// "example.com" (the domain and its subdomains), "full:example.com",
	// "keyword:google", "regexp:^ads\.", "geosite:category-ru",
	// "rf-geosite:ru-blocked" (runetfreedom lists)
	Domains []string `json:"domains,omitempty"`
	// "1.2.3.4", "10.0.0.0/8", "geoip:ru", "rf-geoip:ru-blocked"
	IPs []string `json:"ips,omitempty"`
	// "443", "6881-6889"
	Ports []string `json:"ports,omitempty"`
	// "telegram.exe", a full path, or a folder ending in "\" (every program
	// inside it, subfolders too)
	Processes []string `json:"processes,omitempty"`
	// sniffed protocols: http, tls, quic, dns, stun, bittorrent, ...
	Protocols []string `json:"protocols,omitempty"`
	Network   string   `json:"network,omitempty"` // "", "tcp", "udp"
}

// ProcessMatch tells how a "processes" entry of a rule matches.
type ProcessMatch int

const (
	ProcessName   ProcessMatch = iota // telegram.exe: any program with that name
	ProcessPath                       // C:\Apps\x.exe: exactly that program
	ProcessFolder                     // C:\Games\ (trailing slash): every program inside, subfolders too
)

func ProcessKind(p string) ProcessMatch {
	switch {
	case strings.HasSuffix(p, `\`) || strings.HasSuffix(p, "/"):
		return ProcessFolder
	case strings.ContainsAny(p, `\/`):
		return ProcessPath
	}
	return ProcessName
}

// pathRegex quotes a path, either slash matching both.
func pathRegex(p string) string {
	const sep = `[\\/]`
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' })
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	re := strings.Join(parts, sep)
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") { // \\server\share
		re = sep + sep + re
	}
	if ProcessKind(p) == ProcessFolder {
		re += sep
	}
	return re
}

// absPathRe: a drive path (C:\...) or a network share (\\server\...).
var absPathRe = regexp.MustCompile(`^([A-Za-z]:[\\/]|\\\\)`)

// Protocols sing-box can sniff.
var Protocols = []string{"http", "tls", "quic", "dns", "stun", "bittorrent", "dtls", "ssh", "rdp", "ntp"}

// Profile is a named, self-contained rule list. Exactly one profile is
// active; profiles never mix ("RU direct", "Games", "Everything via proxy").
type Profile struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	RemoteDNSForAll bool        `json:"remote_dns_for_all"`
	Rules           []RouteRule `json:"rules"`
}

// Routing is the profile in the form Build takes.
func (p Profile) Routing() Routing {
	return Routing{Enabled: true, RemoteDNSForAll: p.RemoteDNSForAll, Rules: p.Rules}
}

const (
	ProfileRU       = "ru"
	ProfileProxyAll = "proxy-all"
)

// DefaultProfiles are created on first run, named in the current language.
func DefaultProfiles() []Profile {
	return []Profile{
		{ID: ProfileRU, Name: i18n.T("Russia direct", "Россия напрямую"), Rules: DefaultRouting().Rules},
		{ID: ProfileProxyAll, Name: i18n.T("Everything via proxy", "Всё через прокси"), Rules: []RouteRule{}},
	}
}

func DefaultRouting() Routing {
	return Routing{
		Enabled: true,
		Rules: []RouteRule{
			{Name: i18n.T("Russian sites", "Российские сайты"), Enabled: true, Action: ActionDirect, Domains: []string{"geosite:category-ru"}},
			{Name: i18n.T("Russian IPs", "Российские IP"), Enabled: true, Action: ActionDirect, IPs: []string{"geoip:ru"}},
			{Name: i18n.T("Ads", "Реклама"), Enabled: false, Action: ActionBlock, Domains: []string{"geosite:category-ads-all"}},
		},
	}
}

var listNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9!@._-]*$`)

// ValidateRouting reports the first problem per rule, in Russian.
func ValidateRouting(r Routing) error {
	var errs []string
	for i, rule := range r.Rules {
		if err := validateRule(rule); err != nil {
			name := rule.Name
			if name == "" {
				name = fmt.Sprintf("#%d", i+1)
			}
			errs = append(errs, i18n.F("rule «%s»: %v", "правило «%s»: %v", name, err))
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func validateRule(r RouteRule) error {
	switch r.Action {
	case ActionProxy, ActionDirect, ActionBlock:
	case ActionServer:
		if r.Server == nil || r.Server.Sub == "" || r.Server.Tag == "" {
			return errors.New(i18n.T("no server picked", "не выбран сервер"))
		}
	default:
		return i18n.E("unknown action %q", "неизвестное действие %q", r.Action)
	}
	if len(r.Domains)+len(r.IPs)+len(r.Ports)+len(r.Processes)+len(r.Protocols) == 0 && r.Network == "" {
		return errors.New(i18n.T("no conditions set", "не задано ни одного условия"))
	}
	for _, d := range r.Domains {
		kind, v := splitPrefix(d)
		switch kind {
		case "", "full", "keyword":
			if v == "" || strings.ContainsAny(v, " /") {
				return i18n.E("invalid domain %q", "неверный домен %q", d)
			}
		case "regexp":
			if _, err := regexp.Compile(v); err != nil {
				return i18n.E("invalid regular expression %q", "неверное регулярное выражение %q", v)
			}
		case "geosite", "rf-geosite", "list":
			if !listNameRe.MatchString(v) {
				return i18n.E("invalid list name %q", "неверное имя списка %q", d)
			}
		default:
			return i18n.E("unknown prefix %q (use full:, keyword:, regexp:, geosite:, rf-geosite:, list:)",
				"неизвестный префикс %q (есть full:, keyword:, regexp:, geosite:, rf-geosite:, list:)", kind+":")
		}
	}
	for _, ip := range r.IPs {
		if kind, v := splitPrefix(ip); isIPList(kind) {
			if !listNameRe.MatchString(v) {
				return i18n.E("invalid list name %q", "неверное имя списка %q", ip)
			}
			continue
		}
		if _, err := parseCIDR(ip); err != nil {
			return i18n.E("invalid IP or subnet %q (or a geoip:name / rf-geoip:name list)", "неверный IP или подсеть %q (или список geoip:имя / rf-geoip:имя)", ip)
		}
	}
	for _, p := range r.Ports {
		if _, _, err := parsePortRange(p); err != nil {
			return err
		}
	}
	for _, p := range r.Processes {
		if ProcessKind(p) != ProcessName && !absPathRe.MatchString(p) {
			return i18n.E(`%q is not a full path (like C:\Apps\app.exe or C:\Games\)`,
				`%q — не полный путь (нужно вроде C:\Apps\app.exe или C:\Games\)`, p)
		}
	}
	for _, p := range r.Protocols {
		if !slices.Contains(Protocols, p) {
			return i18n.E("unknown protocol %q", "неизвестный протокол %q", p)
		}
	}
	switch r.Network {
	case "", "tcp", "udp":
	default:
		return i18n.E("unknown network %q", "неизвестная сеть %q", r.Network)
	}
	return nil
}

func splitPrefix(s string) (kind, value string) {
	k, v, ok := strings.Cut(s, ":")
	if !ok {
		return "", s
	}
	switch k {
	case "full", "keyword", "regexp", "geosite", "geoip", "rf-geosite", "rf-geoip", "list":
		return k, v
	}
	return k, v // unknown prefix (or an IPv6 address): callers decide
}

// List prefixes: geosite:/geoip: are SagerNet's lists, rf-geosite:/rf-geoip:
// runetfreedom's (russia-v2ray-rules-dat: ru-blocked, refilter, ...).
// list: is one of the user's own (CustomList), domains and addresses alike.
func isSiteList(kind string) bool { return kind == "geosite" || kind == "rf-geosite" || kind == "list" }
func isIPList(kind string) bool   { return kind == "geoip" || kind == "rf-geoip" || kind == "list" }

func parseCIDR(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		return netip.ParsePrefix(s)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func parsePortRange(s string) (lo, hi int, err error) {
	a, b, isRange := strings.Cut(strings.TrimSpace(s), "-")
	if !isRange {
		b = a
	}
	lo, err1 := strconv.Atoi(strings.TrimSpace(a))
	hi, err2 := strconv.Atoi(strings.TrimSpace(b))
	if err1 != nil || err2 != nil || lo < 1 || hi > 65535 || lo > hi {
		return 0, 0, i18n.E("invalid port %q", "неверный порт %q", s)
	}
	return lo, hi, nil
}

// ---- rule-sets ----

// RuleSet is a sing-box binary rule-set referenced as geosite:/geoip:
// (or rf-geosite:/rf-geoip:).
type RuleSet struct{ Tag, URL string }

const runetfreedom = "https://raw.githubusercontent.com/runetfreedom/russia-v2ray-rules-dat/release/sing-box/"

// CustomList is a list of the user's own, used in rules as list:Name: a
// sing-box rule-set (.srs or source .json) or plain text, one domain, IP or
// subnet per line (full:/keyword:/regexp: as in rules).
type CustomList struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

var (
	customMu    sync.Mutex
	customLists = map[string]string{} // name -> URL
)

// ListName is a rule-set's name as rules write it: "geosite:category-ru",
// "rf-geoip:ru", "list:mine".
func ListName(tag string) string {
	for _, k := range []string{"rf-geosite", "rf-geoip", "geosite", "geoip", "list"} {
		if strings.HasPrefix(tag, k+"-") {
			return k + ":" + strings.TrimPrefix(tag, k+"-")
		}
	}
	return tag
}

// SetCustomLists makes the user's lists known to the rules (list:Name).
func SetCustomLists(ls []CustomList) {
	m := map[string]string{}
	for _, l := range ls {
		m[l.Name] = l.URL
	}
	customMu.Lock()
	customLists = m
	customMu.Unlock()
}

// CheckCustomList checks a new list's name and link.
func CheckCustomList(l CustomList) error {
	if !listNameRe.MatchString(l.Name) {
		return i18n.E("invalid list name %q: small latin letters, digits, - _ .", "неверное имя списка %q: строчные латинские буквы, цифры, - _ .", l.Name)
	}
	if u, err := url.Parse(l.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return i18n.E("invalid list link %q", "неверная ссылка на список %q", l.URL)
	}
	return nil
}

func ruleSetFor(kind, name string) RuleSet {
	switch kind {
	case "list":
		customMu.Lock()
		u := customLists[name]
		customMu.Unlock()
		return RuleSet{"list-" + name, u}
	case "geosite":
		return RuleSet{"geosite-" + name, "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-" + name + ".srs"}
	case "rf-geosite":
		return RuleSet{"rf-geosite-" + name, runetfreedom + "rule-set-geosite/geosite-" + name + ".srs"}
	case "rf-geoip":
		return RuleSet{"rf-geoip-" + name, runetfreedom + "rule-set-geoip/geoip-" + name + ".srs"}
	}
	return RuleSet{"geoip-" + name, "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-" + name + ".srs"}
}

// AllRuleSets lists the rule-sets of enabled rules of all profiles, so
// switching profiles finds its lists already downloaded.
func AllRuleSets(ps []Profile) []RuleSet {
	var out []RuleSet
	seen := map[string]bool{}
	for _, p := range ps {
		for _, rs := range p.Routing().RuleSets() {
			if !seen[rs.Tag] {
				seen[rs.Tag] = true
				out = append(out, rs)
			}
		}
	}
	return out
}

// RuleSets lists the rule-sets used by enabled rules.
func (r Routing) RuleSets() []RuleSet {
	var out []RuleSet
	seen := map[string]bool{}
	if !r.Enabled {
		return nil
	}
	for _, rule := range r.Rules {
		if !rule.Enabled {
			continue
		}
		for _, v := range append(append([]string{}, rule.Domains...), rule.IPs...) {
			if kind, name := splitPrefix(v); isSiteList(kind) || isIPList(kind) {
				rs := ruleSetFor(kind, name)
				if !seen[rs.Tag] {
					seen[rs.Tag] = true
					out = append(out, rs)
				}
			}
		}
	}
	return out
}

// compiledRule is one user rule in sing-box form; dns holds its domain
// matchers when the rule is purely about domains (their DNS goes where the
// traffic does), outbound where it sends the traffic ("" blocks).
type compiledRule struct {
	route    M
	dns      M
	outbound string
}

// compileRule converts a rule; ok=false when it can't be used yet because
// all its domain/IP conditions are rule-sets that aren't available.
// server finds the outbound of a ServerRef ("" when the server is gone).
func compileRule(r RouteRule, available func(tag string) bool, server func(ServerRef) string) (c compiledRule, ok bool) {
	m := M{}
	dns := M{}
	var ruleSets, dnsRuleSets []string
	add := func(key, v string) {
		l, _ := m[key].([]string)
		m[key] = append(l, v)
	}
	hadAddr := len(r.Domains)+len(r.IPs) > 0
	addrs := 0

	for _, d := range r.Domains {
		kind, v := splitPrefix(d)
		key := map[string]string{"": "domain_suffix", "full": "domain", "keyword": "domain_keyword", "regexp": "domain_regex"}[kind]
		if isSiteList(kind) {
			rs := ruleSetFor(kind, v)
			if !available(rs.Tag) {
				continue
			}
			ruleSets = append(ruleSets, rs.Tag)
			dnsRuleSets = append(dnsRuleSets, rs.Tag)
			addrs++
			continue
		}
		add(key, v)
		l, _ := dns[key].([]string)
		dns[key] = append(l, v)
		addrs++
	}
	for _, ip := range r.IPs {
		if kind, v := splitPrefix(ip); isIPList(kind) {
			rs := ruleSetFor(kind, v)
			if !available(rs.Tag) {
				continue
			}
			ruleSets = append(ruleSets, rs.Tag)
			addrs++
			continue
		}
		p, _ := parseCIDR(ip)
		add("ip_cidr", p.String())
		addrs++
	}
	if hadAddr && addrs == 0 {
		return c, false
	}
	if len(ruleSets) > 0 {
		m["rule_set"] = ruleSets
	}
	if len(dnsRuleSets) > 0 {
		dns["rule_set"] = dnsRuleSets
	}

	var ports []int
	var ranges []string
	for _, p := range r.Ports {
		lo, hi, _ := parsePortRange(p)
		if lo == hi {
			ports = append(ports, lo)
		} else {
			ranges = append(ranges, fmt.Sprintf("%d:%d", lo, hi))
		}
	}
	if len(ports) > 0 {
		m["port"] = ports
	}
	if len(ranges) > 0 {
		m["port_range"] = ranges
	}
	// All kinds go into one process_path_regex list: sing-box ANDs
	// process_name with process_path_regex, so a rule with a name and a
	// folder would match nothing. Windows ignores case and takes / for \.
	// (A name is matched the same way: process_name is case-sensitive.)
	for _, p := range r.Processes {
		switch ProcessKind(p) {
		case ProcessFolder: // every program inside, subfolders too
			add("process_path_regex", "(?i)^"+pathRegex(p))
		case ProcessPath:
			add("process_path_regex", "(?i)^"+pathRegex(p)+"$")
		default: // the name in any folder
			add("process_path_regex", `(?i)(^|[\\/])`+regexp.QuoteMeta(p)+"$")
		}
	}
	if len(r.Protocols) > 0 {
		m["protocol"] = r.Protocols
	}
	if r.Network != "" {
		m["network"] = r.Network
	}

	switch r.Action {
	case ActionBlock:
	case ActionDirect:
		c.outbound = "direct"
	case ActionServer:
		if server != nil && r.Server != nil {
			c.outbound = server(*r.Server)
		}
	default:
		c.outbound = "proxy-out"
	}
	if c.outbound == "" {
		m["action"] = "reject"
	} else {
		m["outbound"] = c.outbound
	}
	// DNS: only rules that are purely about domains pick a DNS server; a
	// port/process condition can't be known at DNS time.
	if c.outbound != "" && len(r.IPs)+len(r.Ports)+len(r.Processes)+len(r.Protocols) == 0 && r.Network == "" && len(dns) > 0 {
		c.dns = dns
	}
	c.route = m
	return c, true
}

// RenameServer points rules that send traffic through server from to to
// (a chain's name follows its servers).
func RenameServer(ps []Profile, from, to ServerRef) {
	for _, p := range ps {
		for i := range p.Rules {
			if r := &p.Rules[i]; r.Server != nil && *r.Server == from {
				r.Server = &ServerRef{Sub: to.Sub, Tag: to.Tag}
			}
		}
	}
}

// Servers lists the servers enabled rules send traffic through.
func (r Routing) Servers() []ServerRef {
	if !r.Enabled {
		return nil
	}
	var out []ServerRef
	for _, rule := range r.Rules {
		if rule.Enabled && rule.Action == ActionServer && rule.Server != nil {
			out = append(out, *rule.Server)
		}
	}
	return out
}
