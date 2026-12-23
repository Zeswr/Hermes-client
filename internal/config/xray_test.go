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

// Servers saved before Xray 26.2 carry allowInsecure, which makes Xray refuse
// to start: it is dropped when the config is built.
func TestXrayWithoutAllowInsecure(t *testing.T) {
	x := json.RawMessage(`{"protocol":"vless","streamSettings":{"network":"xhttp","security":"tls","tlsSettings":{"serverName":"h","allowInsecure":true}}}`)
	o, _ := json.Marshal(map[string]any{"type": "vless", "tag": "a", "server": "h", "xray": x, "xray_only": true})
	_, xr, err := SplitXray([]subscription.Node{{Tag: "a", Type: "vless", Outbound: o}}, "", "p", false, func() (int, error) { return 1, nil })
	if err != nil || xr == nil {
		t.Fatal(err)
	}
	s := string(xr.Servers[0].Outbound)
	if strings.Contains(s, "allowInsecure") || !strings.Contains(s, `"serverName":"h"`) {
		t.Fatalf("got %s", s)
	}
}

// Servers saved by 1.1.0 keep VLESS in the nested "vnext" Xray 26.12.22
// refuses: it becomes flat settings, as is the socks outbound of a chain.
func TestXrayFlatSettings(t *testing.T) {
	x := json.RawMessage(`{"protocol":"vless","settings":{"vnext":[{"address":"h","port":443,"users":[{"id":"u","encryption":"e","flow":"f"}]}]},"streamSettings":{"network":"xhttp"}}`)
	o, _ := json.Marshal(map[string]any{"type": "vless", "tag": "a", "server": "h", "detour": "b", "xray": x, "xray_only": true})
	_, xr, err := SplitXray([]subscription.Node{{Tag: "a", Type: "vless", Outbound: o}}, "", "p", false, func() (int, error) { return 7, nil })
	if err != nil || xr == nil {
		t.Fatal(err)
	}
	raw, err := xr.Config()
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Outbounds []struct {
			Settings map[string]any `json:"settings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(raw, &c); err != nil || len(c.Outbounds) != 2 {
		t.Fatalf("%v %s", err, raw)
	}
	via, vless := c.Outbounds[0].Settings, c.Outbounds[1].Settings
	if via["address"] != "127.0.0.1" || via["port"] != 7.0 || via["user"] != "via0" || via["pass"] != "p" || via["servers"] != nil {
		t.Errorf("socks %v", via)
	}
	if vless["vnext"] != nil || vless["address"] != "h" || vless["port"] != 443.0 || vless["id"] != "u" ||
		vless["encryption"] != "e" || vless["flow"] != "f" {
		t.Errorf("vless %v", vless)
	}
}
