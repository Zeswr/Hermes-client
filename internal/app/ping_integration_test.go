//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hermes/internal/clashapi"
	"hermes/internal/config"
	"hermes/internal/core"
	"hermes/internal/ping"
	"hermes/internal/subscription"
)

// The generated config's ping inbound routes user nN to node N; the warm
// measurement must be well below sing-box's own delay test for the same node.
func TestUnifiedDelayThroughPingInbound(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	for _, a := range []string{"127.0.0.1:65095", "127.0.0.1:65096", "127.0.0.1:65097"} {
		l, err := net.Listen("tcp", a)
		if err != nil {
			t.Skipf("%s busy", a)
		}
		l.Close()
	}

	// "servers" are direct outbounds: the path is real, just without a proxy
	nodes := []subscription.Node{
		{Tag: "A", Type: "direct", Outbound: []byte(`{"type":"direct","tag":"A"}`)},
		{Tag: "B", Type: "direct", Outbound: []byte(`{"type":"direct","tag":"B"}`)},
	}
	s := config.DefaultSettings()
	s.DisableTUN = true
	s.Routing.Enabled = false
	s.MixedPort, s.PingPort, s.ClashPort = 65095, 65096, 65097
	cfg, err := config.Build(s, nodes)
	if err != nil {
		t.Fatal(err)
	}
	m, err := core.NewManager(core.Options{Binary: bin, WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), withUDPDNS(t, cfg)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(context.Background()) })

	res := ping.ViaInbound(s, []string{"A", "B"}, nil)
	if res["A"].Delay <= 0 || res["B"].Delay <= 0 || len(res["A"].Country) != 2 {
		t.Fatalf("ping results %+v", res)
	}

	c := clashapi.New("127.0.0.1:65097", s.ClashSecret)
	cold, err := c.Delay(context.Background(), "A", config.URLTestURL, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("unified delay A=%dms B=%dms; sing-box https test A=%dms; exit country %s", res["A"].Delay, res["B"].Delay, cold, res["A"].Country)
	if res["A"].Delay > cold {
		t.Errorf("warm delay %d should not exceed sing-box's cold test %d", res["A"].Delay, cold)
	}

	// a wrong user is rejected by the ping inbound, not routed anywhere
	bad := s
	bad.SocksPassword = "wrong"
	if r := ping.ViaInbound(bad, []string{"A"}, nil); r["A"].Delay != -1 || r["A"].Country != "" {
		t.Errorf("wrong password: %v", r)
	}
}

// withUDPDNS adapts a generated config to run next to the user's TUN VPN:
// with auto_detect_interface the test core binds to the physical adapter,
// where that VPN's strict_route blocks DNS; plain UDP DNS via the VPN works.
func withUDPDNS(t *testing.T, cfg []byte) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		t.Fatal(err)
	}
	for _, s := range m["dns"].(map[string]any)["servers"].([]any) {
		if s := s.(map[string]any); s["tag"] == "dns-local" && s["type"] == "local" {
			s["type"], s["server"] = "udp", "1.1.1.1"
		}
	}
	delete(m["route"].(map[string]any), "auto_detect_interface")
	out, _ := json.Marshal(m)
	return out
}
