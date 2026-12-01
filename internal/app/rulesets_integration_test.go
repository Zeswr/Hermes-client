//go:build integration

package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hermes/internal/config"
	"hermes/internal/core"
	"hermes/internal/rulesets"
	"hermes/internal/subscription"
)

// Downloads the real rule-sets through a core whose "server" is direct,
// using the password-protected mixed inbound like the app does.
func TestDownloadRuleSetsThroughCore(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	l, err := net.Listen("tcp", "127.0.0.1:65086")
	if err != nil {
		t.Skip("port busy")
	}
	l.Close()

	m, err := core.NewManager(core.Options{Binary: bin, WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	cfg := `{"log":{"level":"warn"},
	  "dns":{"servers":[{"type":"udp","tag":"d","server":"1.1.1.1"}]},
	  "inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":65086,"users":[{"username":"hermes","password":"p+w/d"}]}],
	  "outbounds":[{"type":"direct","tag":"direct"}],
	  "route":{"final":"direct","default_domain_resolver":"d"}}`
	if err := m.Start(context.Background(), []byte(cfg)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(context.Background()) })

	dir := t.TempDir()
	// SagerNet's lists and runetfreedom's
	routing := config.DefaultRouting()
	routing.Rules = append(routing.Rules, config.RouteRule{Name: "rf", Enabled: true, Action: config.ActionProxy,
		Domains: []string{"rf-geosite:ru-blocked"}, IPs: []string{"rf-geoip:ru-blocked"}})
	sets := routing.RuleSets()
	if len(sets) != 4 { // the ads rule is off
		t.Fatalf("rule-sets %+v", sets)
	}
	if _, err := rulesets.Download(context.Background(), dir, "socks5://hermes:wrong@127.0.0.1:65086", sets); err == nil {
		t.Fatal("download with a wrong password succeeded")
	}
	// a list that does not exist fails alone, the others still arrive
	withBogus := append(sets, config.RuleSet{Tag: "geosite-no-such-list-hermes", URL: "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-no-such-list-hermes.srs"})
	failed, err := rulesets.Download(context.Background(), dir, "socks5://hermes:p%2Bw%2Fd@127.0.0.1:65086", withBogus)
	if len(failed) != 1 || failed[0] != "geosite-no-such-list-hermes" || err == nil || !strings.Contains(err.Error(), "такого списка нет") {
		t.Fatalf("failed=%v err=%v", failed, err)
	}
	for _, rs := range sets {
		if !rulesets.Present(dir, rs.Tag) || rulesets.Stale(dir, rs.Tag) {
			t.Fatalf("%s missing or stale", rs.Tag)
		}
	}

	// the core accepts them as local rule-sets
	s := config.DefaultSettings()
	s.Routing = routing
	s.RuleSetDir = dir
	s.RuleSetAvailable = func(tag string) bool { return rulesets.Present(dir, tag) }
	s.DisableTUN = true
	nodes := mustNodes(t)
	out, err := config.Build(s, nodes)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, out, 0o600)
	if err := core.Check(context.Background(), bin, path, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"rf-geosite-ru-blocked"`) {
		t.Fatal("the runetfreedom list is not in the config")
	}
}

func mustNodes(t *testing.T) []subscription.Node {
	t.Helper()
	r, err := subscription.Parse([]byte(fixtureLinks(t, "hy2_basic", "vless_reality")))
	if err != nil {
		t.Fatal(err)
	}
	return r.Nodes
}
