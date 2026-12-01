package config

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hermes/internal/subscription"
)

var update = flag.Bool("update", false, "rewrite golden configs (review the diff!)")

// testNodes are the user's three servers in fixture form.
func testNodes(t *testing.T) []subscription.Node {
	t.Helper()
	var links []string
	for _, n := range []string{"hy2_basic", "hy2_userpass", "vless_reality"} {
		b, err := os.ReadFile(filepath.Join("..", "subscription", "testdata", "links", n+".link"))
		if err != nil {
			t.Fatal(err)
		}
		links = append(links, strings.TrimSpace(string(b)))
	}
	r, err := subscription.Parse([]byte(strings.Join(links, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	return r.Nodes
}

func testSettings(routing bool) Settings {
	s := DefaultSettings()
	s.Routing.Enabled = routing
	s.SocksPassword = "TestSocksPw1"
	s.ClashSecret = "test-clash-secret"
	return s
}

var modes = map[string]bool{"routing": true, "plain": false}

func TestBuildGolden(t *testing.T) {
	for name, routing := range modes {
		t.Run(name, func(t *testing.T) {
			got, err := Build(testSettings(routing), testNodes(t))
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", "config_"+name+".json")
			if *update {
				os.MkdirAll("testdata", 0o755)
				if err := os.WriteFile(golden, append(got, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(got)) != strings.TrimSpace(strings.ReplaceAll(string(want), "\r\n", "\n")) {
				t.Errorf("config differs from %s; run with -update and review the diff\n%s", golden, got)
			}
		})
	}
}

// Leak protection must hold in every mode, whatever else changes.
func TestLeakInvariants(t *testing.T) {
	for name, routing := range modes {
		t.Run(name, func(t *testing.T) {
			s := testSettings(routing)
			s.Routing.Rules = append(s.Routing.Rules, RouteRule{Name: "bank", Enabled: true, Action: ActionDirect, Processes: []string{"bank.exe"}})
			raw, err := Build(s, testNodes(t))
			if err != nil {
				t.Fatal(err)
			}
			var c struct {
				DNS       M   `json:"dns"`
				Inbounds  []M `json:"inbounds"`
				Outbounds []M `json:"outbounds"`
				Route     M   `json:"route"`
				Exp       M   `json:"experimental"`
			}
			if err := json.Unmarshal(raw, &c); err != nil {
				t.Fatal(err)
			}
			check := func(ok bool, what string) {
				t.Helper()
				if !ok {
					t.Error(what)
				}
			}

			var tun M
			mixedCount := 0
			for _, in := range c.Inbounds {
				switch in["type"] {
				case "tun":
					tun = in
				case "mixed":
					// main proxy and the ping inbound: loopback, password for every user
					mixedCount++
					check(in["listen"] == "127.0.0.1", "mixed inbound must listen on loopback only")
					users, _ := in["users"].([]any)
					check(len(users) > 0, "mixed inbound must require a password")
					for _, u := range users {
						check(u.(M)["password"] != "", "mixed inbound user without password")
					}
				default:
					t.Errorf("unexpected inbound %v", in["type"])
				}
			}
			check(mixedCount == 2, "expected main and ping mixed inbounds")
			check(tun != nil, "no TUN inbound")
			check(tun["strict_route"] == true, "strict_route must be on (DNS leaks via other adapters)")
			check(tun["auto_route"] == true, "auto_route must be on")
			hasV6 := false
			for _, a := range tun["address"].([]any) {
				hasV6 = hasV6 || strings.Contains(a.(string), ":")
			}
			check(hasV6, "TUN needs an IPv6 address, otherwise IPv6 bypasses the proxy")

			rules := c.Route["rules"].([]any)
			// the ping inbound reaches only its nodes: a reject closes it
			// before any user rule could route it elsewhere
			pingReject := false
			for _, r := range rules {
				r := r.(M)
				if r["inbound"] == "ping-in" && r["action"] == "reject" {
					pingReject = true
				}
				if r["inbound"] == nil && r["action"] == nil && pingReject == false && r["outbound"] != nil && r["ip_is_private"] == nil {
					t.Errorf("user rule before the ping-in reject: %v", r)
				}
			}
			check(pingReject, "ping-in must end with reject")
			check(rules[0].(M)["action"] == "sniff", "first route rule must be sniff")
			hijackPort := false
			for _, r := range rules {
				r := r.(M)
				check(!(r["protocol"] == "dns" && r["action"] == "hijack-dns"),
					"DNS must not be hijacked by sniffed protocol: other UDP can look like a query")
			}
			for _, r := range rules[:2] {
				r := r.(M)
				hijackPort = hijackPort || (r["port"] == float64(53) && r["action"] == "hijack-dns")
			}
			check(hijackPort, "DNS must be hijacked by port 53 right after sniff")
			check(c.Route["final"] == "proxy-out", "route.final must be the proxy")

			check(c.DNS["final"] == "dns-remote", "dns.final must be the remote server")
			for _, srv := range c.DNS["servers"].([]any) {
				srv := srv.(M)
				if srv["tag"] == "dns-remote" {
					check(srv["detour"] == "proxy-out", "remote DNS must go through the proxy")
					check(srv["type"] == "tls" || srv["type"] == "https" || srv["type"] == "quic", "remote DNS must be encrypted")
				}
			}
			if !routing {
				check(c.DNS["rules"] == nil, "plain mode must not send any query to local DNS by rule")
				check(c.Route["rule_set"] == nil, "plain mode must not download rule-sets")
			}
			for _, rs := range asList(c.Route["rule_set"]) {
				rs := rs.(M)
				check(rs["type"] == "local" || rs["download_detour"] == "proxy-out", "remote rule-sets must download through the proxy")
			}

			clash := c.Exp["clash_api"].(M)
			check(strings.HasPrefix(clash["external_controller"].(string), "127.0.0.1:"), "Clash API must be loopback only")
			check(clash["secret"] != "", "Clash API needs a secret")

			check(!strings.Contains(string(raw), "package_name"), "Android-only package_name must not be used")
		})
	}
}

func TestBuildDetails(t *testing.T) {
	nodes := testNodes(t)
	s := testSettings(true)
	s.Selected = "Netherlands VLESS"
	s.Routing.Rules = append(s.Routing.Rules, RouteRule{Name: "bank", Enabled: true, Action: ActionDirect, Processes: []string{"bank.exe"}})
	raw, err := Build(s, nodes)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Outbounds []M `json:"outbounds"`
		Route     M   `json:"route"`
	}
	json.Unmarshal(raw, &c)
	if c.Outbounds[0]["default"] != "Netherlands VLESS" {
		t.Errorf("selector default = %v", c.Outbounds[0]["default"])
	}
	for _, o := range c.Outbounds[2:5] {
		if o["domain_resolver"] != "dns-local" {
			t.Errorf("%v: domain_resolver = %v", o["tag"], o["domain_resolver"])
		}
	}
	if !strings.Contains(string(raw), `bank\\.exe$`) {
		t.Error("direct process rule missing")
	}

	// unknown selection falls back to the first node; IP servers get no resolver
	ipNode, _, _ := subscription.ParseLink("hy2://pw@1.2.3.4:443#IP")
	b, _ := json.Marshal(ipNode)
	s.Selected = "gone"
	raw, err = Build(s, []subscription.Node{{Tag: "IP", Type: "hysteria2", Outbound: b}})
	if err != nil {
		t.Fatal(err)
	}
	var c2 struct {
		Outbounds []M `json:"outbounds"`
	}
	json.Unmarshal(raw, &c2)
	if c2.Outbounds[0]["default"] != "IP" || c2.Outbounds[2]["domain_resolver"] != nil {
		t.Errorf("got %v / %v", c2.Outbounds[0]["default"], c2.Outbounds[2]["domain_resolver"])
	}

	if _, err := Build(s, nil); err == nil {
		t.Error("Build without nodes succeeded")
	}
}

func TestLocalRuleSets(t *testing.T) {
	s := testSettings(true)
	s.RuleSetDir = `C:\data\rules`
	s.RuleSetAvailable = func(string) bool { return true }
	raw, err := Build(s, testNodes(t))
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Route struct {
			RuleSet []M `json:"rule_set"`
		} `json:"route"`
	}
	json.Unmarshal(raw, &c)
	if len(c.Route.RuleSet) != 2 {
		t.Fatalf("rule sets: %v", c.Route.RuleSet)
	}
	for _, rs := range c.Route.RuleSet {
		want := filepath.Join(`C:\data\rules`, rs["tag"].(string)+".srs")
		if rs["type"] != "local" || rs["path"] != want || rs["url"] != nil {
			t.Errorf("rule set %v", rs)
		}
	}
}

func TestSocksURL(t *testing.T) {
	s := testSettings(true)
	if got := s.SocksURL(); got != "socks5://hermes:TestSocksPw1@127.0.0.1:65081" {
		t.Errorf("SocksURL = %s", got)
	}
	if a, b := RandomSecret(12), RandomSecret(12); len(a) != 12 || a == b {
		t.Errorf("RandomSecret: %q %q", a, b)
	}
}
