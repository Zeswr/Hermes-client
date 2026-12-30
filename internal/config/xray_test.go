package config

import (
	"encoding/json"
	"errors"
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

// 1.1.1 saved Gecko without a size as "0-0": Xray took it for Salamander.
func TestXrayGeckoSize(t *testing.T) {
	for size, want := range map[string]string{"0-0": "512-1200", "600-1100": "600-1100"} {
		raw := upToDate(json.RawMessage(`{"streamSettings":{"finalmask":{"udp":[{"type":"salamander","settings":{"password":"op","packetSize":"` + size + `"}}]}}}`))
		if !strings.Contains(string(raw), `"packetSize":"`+want+`"`) {
			t.Errorf("%s: %s", size, raw)
		}
	}
}

// XHTTP with a download server of its own: in a chain it is reached through
// the chain too (penetrate), its name by the local DNS, and what Xray refuses
// goes from saved servers.
func TestXrayDownloadServer(t *testing.T) {
	raw := upToDate(json.RawMessage(`{"protocol":"vless","streamSettings":{"network":"xhttp","xhttpSettings":{"extra":{"downloadSettings":{
		"address":"d.example","tlsSettings":{"allowInsecure":true}}}}}}`))
	if strings.Contains(string(raw), "allowInsecure") {
		t.Errorf("allowInsecure left: %s", raw)
	}
	x := &Xray{ViaPort: 1, Servers: []XrayServer{{Tag: "a", Port: 2, Host: "h.example", Outbound: raw, Via: "first"}}}
	if h := x.hosts(); len(h) != 2 || h[1] != "d.example" {
		t.Errorf("hosts: %v", h)
	}
	cfg, err := x.Config()
	if err != nil || !strings.Contains(string(cfg), `"penetrate": true`) {
		t.Errorf("%v %s", err, cfg)
	}
}

// h2 among the ALPN of WebSocket and HTTPUpgrade: a server that knows h2
// picks it and the connection fails (both cores).
func TestOnlyHTTP1(t *testing.T) {
	for typ, want := range map[string]string{"ws": "http/1.1", "httpupgrade": "http/1.1", "grpc": "h2"} {
		r, err := subscription.Parse([]byte("vless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@h.example:443?security=tls&alpn=h2,http/1.1&type=" + typ))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Build(DefaultSettings(), r.Nodes)
		if err != nil {
			t.Fatal(err)
		}
		_, x, err := SplitXray(r.Nodes, "", "p", true, func() (int, error) { return 1, nil })
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Outbounds []struct{ TLS struct{ ALPN []string } }
		}
		var xo struct {
			StreamSettings struct{ TLSSettings struct{ ALPN []string } }
		}
		_, _ = json.Unmarshal(cfg, &c), json.Unmarshal(x.Servers[0].Outbound, &xo)
		if a := c.Outbounds[2].TLS.ALPN; len(a) == 0 || a[0] != want {
			t.Errorf("%s: sing-box alpn %v", typ, a)
		}
		if a := xo.StreamSettings.TLSSettings.ALPN; len(a) == 0 || a[0] != want {
			t.Errorf("%s: Xray alpn %v", typ, a)
		}
	}
}

// The DNS server asked for the ECH config is reached as the server is, and a
// refused server leaves the numbers of the others alone.
func TestXrayECHAndRefused(t *testing.T) {
	ech := json.RawMessage(`{"protocol":"vless","streamSettings":{"security":"tls","tlsSettings":{"echConfigList":"a.example+https://dns.example/q"}}}`)
	x := &Xray{Password: "p", Interface: "Ethernet", Servers: []XrayServer{
		{Tag: "bad", Port: 1, Outbound: json.RawMessage(`{"protocol":"vless"}`)},
		{Tag: "ech", Port: 2, Outbound: ech}, {Tag: "chain", Port: 3, Outbound: ech, Via: "A"}}}
	if h := x.hosts(); len(h) != 1 || h[0] != "dns.example" {
		t.Errorf("hosts %v", h)
	}
	if s := x.Refuse(errors.New("x > infra/conf: failed to build outbound config with tag out-0 > infra/conf: why")); s == nil || s.Tag != "bad" || s.Broken != "why" {
		t.Fatalf("refused %+v", s)
	}
	if x.Refuse(errors.New("with tag out-0 > again")) != nil || x.Refuse(errors.New("with tag out-9")) != nil || x.Refuse(errors.New("port in use")) != nil {
		t.Error("refused twice, or nobody")
	}
	if x.BrokenServer("bad") == nil || x.BrokenServer("ech") != nil || !x.Works() {
		t.Error("BrokenServer")
	}
	x.Hosts = map[string]string{"dns.example": "192.0.2.1"}
	raw, err := x.Config()
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(raw)
	for _, want := range []string{`"out-1"`, `"out-2"`, `"user": "via2"`, `"dns.example": "192.0.2.1"`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("no %s in %s", want, cfg)
		}
	}
	if strings.Contains(cfg, `"out-0"`) {
		t.Error("the refused server is in")
	}
	var c struct {
		Outbounds []struct {
			Tag    string
			Stream struct {
				TLS struct{ EchSockopt map[string]any } `json:"tlsSettings"`
			} `json:"streamSettings"`
		}
	}
	_ = json.Unmarshal(raw, &c)
	for _, o := range c.Outbounds {
		opt := o.Stream.TLS.EchSockopt
		if o.Tag == "out-1" && opt["interface"] != "Ethernet" || o.Tag == "out-2" && (opt["dialerProxy"] != "via-2" || opt["interface"] != nil) {
			t.Errorf("%s: %v", o.Tag, opt)
		}
	}
}

// Nodes of a chain come with those before them; a renamed server is known.
func TestNodesForPing(t *testing.T) {
	n := func(tag, more string) subscription.Node {
		return subscription.Node{Tag: tag, Outbound: json.RawMessage(`{"tag":"` + tag + `"` + more + `}`)}
	}
	all := []subscription.Node{n("A", `,"private_key":"k"`), n("B", ""), n("C", `,"detour":"A"`), n("D", `,"detour":"C"`)}
	got := NodesFor(all, map[string]bool{"D": true})
	if len(got) != 3 || got[0].Tag != "A" || got[2].Tag != "D" {
		t.Errorf("%v", got)
	}
	if !SameWireGuard(got, map[string][]byte{"x": []byte(`{"private_key":"k"}`)}) || SameWireGuard(all[1:2], map[string][]byte{"x": []byte(`{}`)}) {
		t.Error("SameWireGuard")
	}
	if ServerID([]byte(`{"tag":"a","server":"s"}`)) != ServerID([]byte(`{"server":"s","tag":"b"}`)) || ServerID([]byte("x")) != "" {
		t.Error("ServerID")
	}
}
