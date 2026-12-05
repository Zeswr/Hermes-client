package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"hermes/internal/subscription"
)

func TestParseDNS(t *testing.T) {
	for in, want := range map[string]M{
		"1.1.1.1":                           {"type": "udp", "server": "1.1.1.1", "server_port": 53},
		" 9.9.9.9:5353 ":                    {"type": "udp", "server": "9.9.9.9", "server_port": 5353},
		"[2606:4700::1111]":                 {"type": "udp", "server": "2606:4700::1111", "server_port": 53},
		"2606:4700::1111":                   {"type": "udp", "server": "2606:4700::1111", "server_port": 53},
		"dns.example.com":                   {"type": "tls", "server": "dns.example.com", "server_port": 853},
		"dns.example.com:8853":              {"type": "tls", "server": "dns.example.com", "server_port": 8853},
		"https://dns.example.com/dns-query": {"type": "https", "server": "dns.example.com", "server_port": 443},
		"https://dns.example.com/custom":    {"type": "https", "server": "dns.example.com", "path": "/custom", "server_port": 443},
		"HTTPS://1.1.1.1":                   {"type": "https", "server": "1.1.1.1", "server_port": 443},
		"tls://1.1.1.1":                     {"type": "tls", "server": "1.1.1.1", "server_port": 853},
		"quic://dns.adguard-dns.com":        {"type": "quic", "server": "dns.adguard-dns.com", "server_port": 853},
		"h3://dns.google/dns-query":         {"type": "h3", "server": "dns.google", "server_port": 443},
		"tcp://8.8.8.8:5353":                {"type": "tcp", "server": "8.8.8.8", "server_port": 5353},
	} {
		got, err := parseDNS(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if !reflect.DeepEqual(got.m, want) {
			t.Errorf("%q: %v, want %v", in, got.m, want)
		}
	}
	if s, err := parseDNS("  "); s != nil || err != nil {
		t.Error("empty must be the default")
	}
	for _, bad := range []string{"localhost", "dns", "http://1.1.1.1", "ftp://x.com", "1.1.1.1:0", "1.1.1.1:70000",
		"tls://1.1.1.1/path", "https://user@dns.google", "https://dns.google/?a=1", "dns..google", "-x.com", "a b.com", "https://"} {
		if err := ValidateDNS(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func dnsBlock(t *testing.T, remote, direct string) M {
	t.Helper()
	s := DefaultSettings()
	s.RemoteDNS, s.DirectDNS = remote, direct
	b, err := Build(s, testNodes(t))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct{ DNS M }
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.DNS
}

func servers(t *testing.T, dns M) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, s := range dns["servers"].([]any) {
		m := s.(map[string]any)
		out[m["tag"].(string)] = m
	}
	return out
}

func TestBuildDNS(t *testing.T) {
	// the defaults, as before
	s := servers(t, dnsBlock(t, "", ""))
	if r := s["dns-remote"]; r["type"] != "tls" || r["server"] != "dns.google" || r["detour"] != "proxy-out" || r["domain_resolver"] != "dns-local" {
		t.Errorf("remote %v", r)
	}
	if l := s["dns-local"]; l["type"] != "local" || len(s) != 2 {
		t.Errorf("local %v, %d servers", l, len(s))
	}

	// addresses: nothing to resolve, no extra server
	s = servers(t, dnsBlock(t, "1.1.1.1", "9.9.9.9"))
	if r := s["dns-remote"]; r["type"] != "udp" || r["server"] != "1.1.1.1" || r["detour"] != "proxy-out" || r["domain_resolver"] != nil {
		t.Errorf("remote %v", r)
	}
	if l := s["dns-local"]; l["type"] != "udp" || l["server"] != "9.9.9.9" || l["detour"] != nil || len(s) != 2 {
		t.Errorf("local %v, %d servers", l, len(s))
	}

	// names: the remote one is found by the direct one, the direct one by
	// the system's DNS
	s = servers(t, dnsBlock(t, "https://dns.example.com/dns-query", "dns.quad9.net"))
	if r := s["dns-remote"]; r["type"] != "https" || r["domain_resolver"] != "dns-local" {
		t.Errorf("remote %v", r)
	}
	if l := s["dns-local"]; l["type"] != "tls" || l["domain_resolver"] != "dns-system" {
		t.Errorf("local %v", l)
	}
	if sys := s["dns-system"]; sys["type"] != "local" {
		t.Errorf("system %v", sys)
	}

	if _, err := Build(Settings{SocksPassword: "x", ClashSecret: "y", RemoteDNS: "nonsense"}, testNodes(t)); err == nil {
		t.Error("bad DNS accepted by Build")
	}
}

// Sites of a server rule resolve through that server; DNS rules keep the
// order of the route rules; a gone server blocks.
func TestBuildServerRules(t *testing.T) {
	nodes := testNodes(t)
	s := testSettings(true)
	de := ServerRef{Sub: "s1", Tag: "DE"}
	s.ServerOutbound = func(r ServerRef) string {
		if r == de {
			return nodes[1].Tag
		}
		return ""
	}
	s.Routing.Rules = []RouteRule{
		{Name: "a", Enabled: true, Action: ActionServer, Server: &de, Domains: []string{"netflix.com"}},
		{Name: "b", Enabled: true, Action: ActionServer, Server: &de, Domains: []string{"nflxvideo.net"}},
		{Name: "c", Enabled: true, Action: ActionDirect, Domains: []string{"ya.ru"}},
		{Name: "d", Enabled: true, Action: ActionProxy, Domains: []string{"x.com"}},
		{Name: "e", Enabled: true, Action: ActionServer, Server: &ServerRef{Sub: "s1", Tag: "gone"}, Domains: []string{"bank.com"}},
		{Name: "f", Enabled: true, Action: ActionDirect, Domains: []string{"vk.com"}},
	}
	b, err := Build(s, nodes)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		DNS   M
		Route M
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	via := servers(t, cfg.DNS)["dns-via-1"]
	if via == nil || via["detour"] != nodes[1].Tag || via["server"] != "dns.google" || len(servers(t, cfg.DNS)) != 3 {
		t.Fatalf("via server %v", cfg.DNS["servers"])
	}
	var got []string
	for _, r := range cfg.DNS["rules"].([]any) {
		m := r.(map[string]any)
		got = append(got, fmt.Sprint(m["server"], " ", m["domain_suffix"]))
	}
	want := []string{"dns-via-1 [netflix.com nflxvideo.net]", "dns-local [ya.ru]", "dns-remote [x.com]", "dns-local [vk.com]"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dns rules\n got %q\nwant %q", got, want)
	}
	var outs []string
	for _, r := range cfg.Route["rules"].([]any) {
		m := r.(map[string]any)
		if d, _ := m["domain_suffix"].([]any); len(d) > 0 {
			outs = append(outs, fmt.Sprint(d[0], " ", m["outbound"], m["action"]))
		}
	}
	want = []string{"netflix.com " + nodes[1].Tag + "<nil>", "nflxvideo.net " + nodes[1].Tag + "<nil>", "ya.ru direct<nil>",
		"x.com proxy-out<nil>", "bank.com <nil>reject", "vk.com direct<nil>"}
	if !reflect.DeepEqual(outs, want) {
		t.Errorf("route rules\n got %q\nwant %q", outs, want)
	}
}

// A "server" that is a direct outbound without options takes no DNS
// server through it (sing-box refuses one): its sites use the local DNS.
func TestBuildServerRulePlainDirect(t *testing.T) {
	nodes := append(testNodes(t), subscription.Node{Tag: "D", Type: "direct", Outbound: []byte(`{"type":"direct","tag":"D"}`)})
	s := testSettings(true)
	d := ServerRef{Sub: "s", Tag: "D"}
	s.ServerOutbound = func(ServerRef) string { return "D" }
	s.Routing.Rules = []RouteRule{{Name: "d", Enabled: true, Action: ActionServer, Server: &d, Domains: []string{"x.com"}}}
	b, err := Build(s, nodes)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct{ DNS M }
	json.Unmarshal(b, &cfg)
	rules := cfg.DNS["rules"].([]any)
	if len(servers(t, cfg.DNS)) != 2 || len(rules) != 1 || rules[0].(map[string]any)["server"] != "dns-local" {
		t.Errorf("dns %v", cfg.DNS)
	}
}
