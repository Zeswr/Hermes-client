// Package config builds the sing-box config from the template and nodes.
//
// The template is reference/config.json minus outbounds, adapted for Windows:
// TUN only, leak protection always on, user routing rules (routing.go).
package config

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"

	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

const (
	DefaultMixedPort = 65081
	DefaultPingPort  = 65085
	DefaultClashPort = 65090
	DefaultMTU       = 9000
	SocksUser        = "hermes"

	URLTestURL = "https://cp.cloudflare.com/generate_204"
	// PingURL is fetched twice over one connection by the app's delay test;
	// plain HTTP so the measured request is a single round trip.
	PingURL = "http://cp.cloudflare.com/generate_204"
	// TraceURL, on the same host, opens that connection and tells where
	// the request came from: "loc=DE" is the server's exit country.
	TraceURL = "http://cp.cloudflare.com/cdn-cgi/trace"
)

type M = map[string]any

type Settings struct {
	// Routing is the active profile, filled in by the app before Build.
	Routing Routing `json:"-"`

	MTU int `json:"mtu"`
	// Stack is the TUN's TCP/IP stack: "system" (default), "mixed", "gvisor".
	Stack         string `json:"stack,omitempty"`
	MixedPort     int    `json:"mixed_port"`
	SocksPassword string `json:"socks_password"`
	ClashPort     int    `json:"clash_port"`
	ClashSecret   string `json:"clash_secret"`
	// PingPort is a loopback inbound for the app's delay test: user "nN"
	// (with SocksPassword) is routed to node N. 0 = none.
	PingPort int    `json:"ping_port"`
	Selected string `json:"selected,omitempty"` // default node (or group) of the selector
	// AutoGroups become urltest groups the selector can point at, each
	// picking the fastest of its servers. nil = one "auto" over all servers.
	AutoGroups []AutoGroup `json:"-"`
	LogLevel   string      `json:"log_level"`
	LogOutput  string      `json:"-"` // a file for the core's log ("": Hermes reads it)
	Xray       *Xray       `json:"-"` // servers a local Xray runs (xray.go); nil: none
	// VLESSCore: "xray" runs every VLESS server through Xray; "" (default)
	// only those sing-box can't run
	VLESSCore string `json:"vless_core,omitempty"`

	// DisableTUN leaves only the local inbounds. Development builds use
	// it so the GUI can be exercised without touching the system's routing.
	DisableTUN bool `json:"-"`
	// Android: the TUN is opened by the app's VpnService; the Windows-only
	// options (system stack, strict route) are left to sing-box's defaults.
	Android bool `json:"-"`
	// RuleSetDir, when set, makes routing use rule-sets the app downloaded
	// there (see RuleSetPath) instead of letting the core fetch them at start.
	// Rules whose lists are not downloaded yet are left out.
	RuleSetDir string `json:"-"`
	// RuleSetAvailable reports downloaded rule-sets (with RuleSetDir).
	RuleSetAvailable func(tag string) bool `json:"-"`
}

// AutoGroup is a urltest group over some of the servers.
type AutoGroup struct {
	Tag       string
	Outbounds []string
}

// Stacks are the TUN stacks: system is the OS's own (fastest), gvisor runs
// in sing-box (most compatible), mixed is system for TCP and gvisor for UDP.
var Stacks = []string{"system", "mixed", "gvisor"}

// DefaultSettings returns settings with fresh random secrets.
func DefaultSettings() Settings {
	return Settings{
		Routing:       DefaultRouting(),
		MTU:           DefaultMTU,
		MixedPort:     DefaultMixedPort,
		PingPort:      DefaultPingPort,
		SocksPassword: RandomSecret(12),
		ClashPort:     DefaultClashPort,
		ClashSecret:   RandomSecret(24),
		LogLevel:      "warn",
	}
}

const secretAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no look-alikes

func RandomSecret(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(secretAlphabet)))
	for i := range b {
		k, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err)
		}
		b[i] = secretAlphabet[k.Int64()]
	}
	return string(b)
}

// SocksURL is shown to the user for apps that should use the proxy directly.
func (s Settings) SocksURL() string {
	return fmt.Sprintf("socks5://%s:%s@127.0.0.1:%d", SocksUser, s.SocksPassword, s.MixedPort)
}

// PingUser is the ping inbound user routed to node i.
func PingUser(i int) string { return fmt.Sprintf("n%d", i) }

// Build returns the full config for the given nodes.
func Build(s Settings, nodes []subscription.Node) ([]byte, error) {
	if len(nodes) == 0 {
		return nil, errors.New(i18n.T("no servers", "нет серверов"))
	}
	nodes, err := withoutXray(nodes)
	if err != nil {
		return nil, err
	}
	if s.SocksPassword == "" || s.ClashSecret == "" {
		return nil, errors.New(i18n.T("SOCKS password or Clash API secret is not set", "не заданы пароль SOCKS или секрет Clash API"))
	}
	if err := ValidateRouting(s.Routing); err != nil {
		return nil, err
	}

	tags := make([]string, 0, len(nodes))
	outbounds, endpoints := []any{}, []any{}
	for _, n := range nodes {
		o, err := withDomainResolver(n.Outbound)
		if err != nil {
			return nil, i18n.E("server %s: %w", "сервер %s: %w", n.Tag, err)
		}
		tags = append(tags, n.Tag)
		if n.Type == "wireguard" { // an endpoint in sing-box, used like an outbound
			endpoints = append(endpoints, o)
		} else {
			outbounds = append(outbounds, o)
		}
	}
	groups := s.AutoGroups
	if groups == nil {
		groups = []AutoGroup{{Tag: "auto", Outbounds: tags}}
	}
	members := []string{}
	var urltests []any
	for _, g := range groups {
		members = append(members, g.Tag)
		urltests = append(urltests, M{"type": "urltest", "tag": g.Tag, "outbounds": g.Outbounds,
			"url": URLTestURL, "interval": "5m"})
	}
	members = append(members, tags...)
	def := s.Selected
	if !contains(members, def) {
		def = tags[0]
	}
	head := append([]any{M{"type": "selector", "tag": "proxy-out", "outbounds": members,
		"default": def, "interrupt_exist_connections": true}}, urltests...)
	outbounds = append(head, outbounds...)
	outbounds = append(outbounds, M{"type": "direct", "tag": "direct"})

	rules, dnsRule, ruleSets := compileRouting(s)
	cfg := M{
		"log":       buildLog(s),
		"dns":       buildDNS(dnsRule, s.Routing.RemoteDNSForAll, s.Xray),
		"inbounds":  buildInbounds(s, len(nodes)),
		"outbounds": outbounds,
		"route":     buildRoute(s, tags, rules, ruleSets),
		// no cache_file: rule-sets are local files and the selected server is
		// in the config, so cache.db would only be one more file on disk
		// (libbox on Android keeps one anyway: android/go/mobile removes it)
		"experimental": M{
			"clash_api": M{
				"external_controller": fmt.Sprintf("127.0.0.1:%d", s.ClashPort),
				"secret":              s.ClashSecret,
			},
		},
	}
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := Validate(out); err != nil {
		return nil, i18n.E("config generator bug: %w", "внутренняя ошибка генератора: %w", err)
	}
	return out, nil
}

// compileRouting turns enabled user rules into route rules, one DNS rule for
// the domains of direct rules, and the rule-sets they reference.
func compileRouting(s Settings) (rules []any, dns M, ruleSets []any) {
	if !s.Routing.Enabled {
		return nil, nil, nil
	}
	available := func(tag string) bool {
		return s.RuleSetDir == "" || (s.RuleSetAvailable != nil && s.RuleSetAvailable(tag))
	}
	used := map[string]bool{}
	dns = M{}
	for _, r := range s.Routing.Rules {
		if !r.Enabled {
			continue
		}
		c, ok := compileRule(r, available)
		if !ok {
			continue
		}
		rules = append(rules, c.route)
		for _, t := range asStrings(c.route["rule_set"]) {
			used[t] = true
		}
		for k, v := range c.dns {
			dns[k] = append(asStrings(dns[k]), v.([]string)...)
		}
	}
	for _, rs := range s.Routing.RuleSets() {
		if used[rs.Tag] {
			ruleSets = append(ruleSets, ruleSet(s, rs))
		}
	}
	if len(dns) == 0 {
		dns = nil
	}
	return rules, dns, ruleSets
}

func buildDNS(directDomains M, remoteForAll bool, x *Xray) M {
	dns := M{
		"servers": []any{
			// DNS-over-TLS through the proxy: the ISP sees no queries.
			M{"tag": "dns-remote", "type": "tls", "server": "dns.google", "server_port": 853,
				"detour": "proxy-out", "domain_resolver": "dns-local"},
			// Only for proxy server domains and domains of direct rules.
			M{"tag": "dns-local", "type": "local"},
		},
		"final":    "dns-remote",
		"strategy": "ipv4_only",
	}
	if directDomains != nil && !remoteForAll {
		// Sites that go direct anyway: resolving them locally gives nearby
		// CDN addresses instead of ones near the proxy.
		rule := M{"server": "dns-local"}
		for k, v := range directDomains {
			rule[k] = v
		}
		dns["rules"] = []any{rule}
	}
	if x != nil {
		if hosts := x.hosts(); len(hosts) > 0 {
			// Xray's servers: the remote DNS may itself need Xray
			rules, _ := dns["rules"].([]any)
			dns["rules"] = append([]any{M{"domain": hosts, "server": "dns-local"}}, rules...)
		}
	}
	return dns
}

func buildInbounds(s Settings, nodes int) []any {
	users := []any{M{"username": SocksUser, "password": s.SocksPassword}}
	inbounds := []any{M{
		"type": "mixed", "tag": "mixed-in",
		"listen": "127.0.0.1", "listen_port": or(s.MixedPort, DefaultMixedPort),
		"users": users,
	}}
	if s.PingPort != 0 {
		var pingUsers []any
		for i := 0; i < nodes; i++ {
			pingUsers = append(pingUsers, M{"username": PingUser(i), "password": s.SocksPassword})
		}
		inbounds = append(inbounds, M{
			"type": "mixed", "tag": "ping-in",
			"listen": "127.0.0.1", "listen_port": s.PingPort,
			"users": pingUsers,
		})
	}
	if x := s.Xray; x != nil && x.ViaPort != 0 {
		var users []any
		for i, srv := range x.Servers {
			if srv.Via != "" {
				users = append(users, M{"username": XrayViaUser(i), "password": x.Password})
			}
		}
		inbounds = append(inbounds, M{"type": "socks", "tag": ChainInbound,
			"listen": "127.0.0.1", "listen_port": x.ViaPort, "users": users})
	}
	if s.DisableTUN {
		return inbounds
	}
	tun := M{
		"type": "tun", "tag": "tun-in",
		// IPv6 address makes TUN capture IPv6 too, otherwise it bypasses the proxy.
		"address":      TunAddresses,
		"mtu":          or(s.MTU, DefaultMTU),
		"auto_route":   true,
		"strict_route": true, // also blocks DNS leaks via other adapters on Windows
		"stack":        or(s.Stack, "system"),
	}
	if s.Android {
		delete(tun, "strict_route")
		if s.Stack == "" {
			delete(tun, "stack") // sing-box's default: mixed
		}
		// the home network bypasses the VPN: casting to the TV, its setup
		// page. Not 172.16/12 or fc00::/7: the TUN's own addresses are there.
		tun["route_exclude_address"] = []string{"10.0.0.0/8", "192.168.0.0/16", "169.254.0.0/16", "fe80::/10"}
	}
	return append([]any{tun}, inbounds...)
}

func buildLog(s Settings) M {
	log := M{"level": or(s.LogLevel, "warn")}
	if s.LogOutput != "" {
		log["output"], log["timestamp"] = s.LogOutput, true
	}
	return log
}

// TunAddresses are the TUN interface's addresses.
var TunAddresses = []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"}

func buildRoute(s Settings, tags []string, userRules, ruleSets []any) M {
	rules := []any{
		M{"action": "sniff"},
		// DNS by port only: a UDP packet on another port that merely parses
		// as a DNS query (Albion Online's server status probe does) must
		// reach its server, not our resolver.
		M{"port": 53, "action": "hijack-dns"},
	}
	if x := s.Xray; x != nil && x.ViaPort != 0 {
		// Xray's servers further along a chain: each user out by the server
		// before it (ahead of the rule sending Xray's own traffic direct)
		for i, srv := range x.Servers {
			if srv.Via != "" {
				rules = append(rules, M{"inbound": ChainInbound, "auth_user": XrayViaUser(i), "outbound": srv.Via})
			}
		}
		rules = append(rules, M{"inbound": ChainInbound, "action": "reject"})
	}
	if s.Xray != nil && s.Xray.Exe != "" { // Android: Xray's sockets are protected instead
		// Xray's own connections to its servers: out direct, not back to it
		rules = append(rules, M{"process_path": []string{s.Xray.Exe}, "outbound": "direct"})
	}
	if s.PingPort != 0 {
		// delay test: each ping user goes to its node, nothing else is allowed
		for i, t := range tags {
			rules = append(rules, M{"inbound": "ping-in", "auth_user": PingUser(i), "outbound": t})
		}
		rules = append(rules, M{"inbound": "ping-in", "action": "reject"})
	}
	rules = append(rules, M{"ip_is_private": true, "outbound": "direct"})
	rules = append(rules, userRules...)

	route := M{
		"rules":                   rules,
		"final":                   "proxy-out",
		"auto_detect_interface":   true,
		"default_domain_resolver": "dns-local",
	}
	if len(ruleSets) > 0 {
		route["rule_set"] = ruleSets
	}
	return route
}

// RuleSetPath is where the app keeps a downloaded rule-set: tag.srs, or
// tag.json for a source one (lists of the user's own may be).
func RuleSetPath(dir, tag string) string {
	srs := filepath.Join(dir, tag+".srs")
	if _, err := os.Stat(srs); err != nil {
		if js := filepath.Join(dir, tag+".json"); fileExists(js) {
			return js
		}
	}
	return srs
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ruleSet refers to a local file when the app manages rule-sets (the core
// then never needs the network to start); otherwise sing-box downloads it
// through the proxy itself.
func ruleSet(s Settings, rs RuleSet) M {
	if s.RuleSetDir != "" {
		path, format := RuleSetPath(s.RuleSetDir, rs.Tag), "binary"
		if strings.HasSuffix(path, ".json") {
			format = "source"
		}
		return M{"type": "local", "tag": rs.Tag, "format": format, "path": path}
	}
	return M{"type": "remote", "tag": rs.Tag, "format": "binary", "url": rs.URL,
		"download_detour": "proxy-out", "update_interval": "7d"}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func asStrings(v any) []string {
	l, _ := v.([]string)
	return l
}

// withDomainResolver decodes a node outbound and makes its server domain
// resolve via local DNS (the proxy can't resolve its own address).
func withDomainResolver(raw json.RawMessage) (M, error) {
	var o M
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&o); err != nil {
		return nil, err
	}
	domain := false
	if server, _ := o["server"].(string); server != "" && net.ParseIP(server) == nil {
		domain = true
	}
	peers, _ := o["peers"].([]any) // WireGuard
	for _, p := range peers {
		if pm, ok := p.(M); ok {
			if a, _ := pm["address"].(string); a != "" && net.ParseIP(a) == nil {
				domain = true
			}
		}
	}
	if _, set := o["domain_resolver"]; domain && !set {
		o["domain_resolver"] = "dns-local"
	}
	return o, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func or[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}
