package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"hermes/internal/subscription"
)

// Bound to an adapter, every outbound carries it in sockopt, next to the
// link's own socket options.
func TestXrayInterface(t *testing.T) {
	x := &Xray{Password: "p", Interface: "Ethernet", Servers: []XrayServer{
		{Tag: "a", Port: 1, Outbound: json.RawMessage(`{"protocol":"vless"}`)},
		{Tag: "b", Port: 2, Outbound: json.RawMessage(`{"protocol":"vless","streamSettings":{"network":"xhttp","sockopt":{"tcpFastOpen":true}}}`)},
	}}
	cfg, err := x.Config()
	if err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("XRAY_CFG"); out != "" {
		_ = os.WriteFile(out, cfg, 0o600)
	}
	var c struct {
		Outbounds []struct {
			Stream struct {
				Sockopt map[string]any `json:"sockopt"`
			} `json:"streamSettings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	for i, o := range c.Outbounds {
		if o.Stream.Sockopt["interface"] != "Ethernet" {
			t.Errorf("outbound %d: sockopt %v", i, o.Stream.Sockopt)
		}
	}
	if c.Outbounds[1].Stream.Sockopt["tcpFastOpen"] != true {
		t.Errorf("link's sockopt lost: %v", c.Outbounds[1].Stream.Sockopt)
	}
}

// A server Xray runs after the first in a chain: its detour becomes Via,
// the core gets a chain inbound whose user goes out by that server (ahead of
// the rule sending xray.exe direct), and Xray dials through it.
func TestXrayVia(t *testing.T) {
	x := json.RawMessage(`{"protocol":"vless","settings":{"vnext":[{"address":"x.example","port":443,"users":[{"id":"u","encryption":"none"}]}]},"streamSettings":{"network":"xhttp"}}`)
	only := `,"xray":` + string(x) + `,"xray_only":true}`
	nodes := []subscription.Node{
		{Tag: "A", Type: "hysteria2", Outbound: json.RawMessage(`{"type":"hysteria2","tag":"A","server":"a.example","server_port":443,"password":"p","tls":{"enabled":true}}`)},
		{Tag: "X2", Type: "vless", Outbound: json.RawMessage(`{"type":"vless","tag":"X2","server":"x.example","server_port":443,"uuid":"u","detour":"A"` + only)},
	}
	port := 40000
	out, xr, err := SplitXray(nodes, `C:\h\xray.exe`, "pw", false, func() (int, error) { port++; return port, nil })
	if err != nil || xr == nil || xr.Servers[0].Via != "A" || xr.ViaPort == 0 {
		t.Fatalf("split: %v %+v", err, xr)
	}
	xr.Interface = "Ethernet"
	cfg, err := xr.Config()
	if err != nil {
		t.Fatal(err)
	}
	var xc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	_ = json.Unmarshal(cfg, &xc)
	stream := xc.Outbounds[1]["streamSettings"].(map[string]any)
	if xc.Outbounds[0]["tag"] != "via-0" || stream["sockopt"].(map[string]any)["dialerProxy"] != "via-0" {
		t.Fatalf("xray outbounds %v", xc.Outbounds)
	}
	if _, bound := stream["sockopt"].(map[string]any)["interface"]; bound {
		t.Fatal("a server reached through the chain inbound got bound to the adapter")
	}

	s := DefaultSettings()
	s.Selected, s.Xray = "X2", xr
	raw, err := Build(s, out)
	if err != nil {
		t.Fatal(err)
	}
	b := string(raw)
	in := strings.Index(b, `"inbound": "chain-in"`)
	direct := strings.Index(b, `"process_path"`)
	if !strings.Contains(b, `"tag": "chain-in"`) || in < 0 || direct < 0 || in > direct ||
		!strings.Contains(b, `"auth_user": "via0"`) {
		t.Fatalf("core config lacks the chain inbound or its rule comes too late:\n%s", b)
	}
}
