package subscription

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Each testdata/links/NAME.link has a hand-written NAME.json with the
// expected sing-box outbound.
func TestParseLinkGolden(t *testing.T) {
	links, _ := filepath.Glob(filepath.Join("testdata", "links", "*.link"))
	if len(links) == 0 {
		t.Fatal("no fixtures")
	}
	for _, lf := range links {
		name := strings.TrimSuffix(filepath.Base(lf), ".link")
		t.Run(name, func(t *testing.T) {
			link, _ := os.ReadFile(lf)
			want, err := os.ReadFile(strings.TrimSuffix(lf, ".link") + ".json")
			if err != nil {
				t.Fatal(err)
			}
			o, _, err := ParseLink(string(link))
			if err != nil {
				t.Fatal(err)
			}
			o.Xray, o.XrayOnly = nil, nil // the sing-box outbound
			got, _ := json.Marshal(o)
			assertJSONEqual(t, got, want)
		})
	}
}

func assertJSONEqual(t *testing.T, got, want []byte) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got invalid JSON: %v", err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want invalid JSON: %v", err)
	}
	if !reflect.DeepEqual(g, w) {
		gi, _ := json.MarshalIndent(g, "", "  ")
		wi, _ := json.MarshalIndent(w, "", "  ")
		t.Errorf("outbound mismatch\n--- got\n%s\n--- want\n%s", gi, wi)
	}
}

func TestParseLinkErrors(t *testing.T) {
	const u = "2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e"
	cases := map[string]string{
		"vless://" + u + "@h:443?encryption=mlkem768x25519plus.native.0rtt.abc": "encryption",
		"vless://" + u + "@h:443?security=reality&sni=a.com":                    "pbk",
		"vless://" + u + "@h:443?security=reality&pbk=abc":                      "sni",
		"vless://" + u + "@h:443?flow=xtls-rprx-direct":                         "flow",
		"vless://@h:443":                 "uuid",
		"vless://" + u + "@h:99999":      "порт",
		"hy2://@h:443":                   "нет пароля",
		"hy2://pw@h:443?obfs=salamander": "obfs-password",
		"hy2://pw@h:443?obfs=other":      "obfs",
		"hy2://pw@h:443?obfs=gecko&obfs-password=x&obfs-packet-size=900-100": "gecko",
		`hy2://pw@h:443?fm={"udp":[{"type":"sudoku"}]}`:                      "sudoku",
		"ss://YmFkLW1ldGhvZDpwYXNz@h:8388":                                   "метод",
		"just text":                                                          "не похоже на ссылку",
	}
	for link, want := range cases {
		_, _, err := ParseLink(link)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseLink(%q) error = %v, want containing %q", link, err, want)
		}
	}
	if _, _, err := ParseLink("anytls://pw@h:443"); !errors.Is(err, ErrUnsupportedScheme) {
		t.Errorf("anytls: %v", err)
	}
}

// Gecko: as obfs=gecko, or as Xray writes it (fm: Salamander with a
// packet size).
func TestParseHysteria2Gecko(t *testing.T) {
	links := []string{
		"hy2://pw@h:443?obfs=gecko&obfs-password=op&obfs-packet-size=600-1100#a",
		`hy2://pw@h:443?fm={"udp":[{"type":"salamander","settings":{"password":"op","packetSize":"600-1100"}}]}#a`,
	}
	for _, link := range links {
		o, _, err := ParseLink(link)
		if err != nil {
			t.Fatal(err)
		}
		if *o.Obfs != (Obfs{Type: "gecko", Password: "op", MinPacketSize: 600, MaxPacketSize: 1100}) {
			t.Errorf("%s: obfs %+v", link, *o.Obfs)
		}
		raw, _ := json.Marshal(o)
		if l := Label(Node{Type: o.Type, Outbound: raw}); l != "hy2+obfs" {
			t.Errorf("label %q", l)
		}
	}
	// pinned, so Xray runs it: no size means the default one
	pinned := "hy2://pw@h:443?obfs=gecko&obfs-password=opop&pinSHA256=" + strings.Repeat("ab", 32)
	for link, want := range map[string]string{pinned: "512-1200", pinned + "&obfs-packet-size=600-1100": "600-1100"} {
		o, _, err := ParseLink(link)
		if err != nil || !strings.Contains(string(o.Xray), `"packetSize":"`+want+`"`) {
			t.Errorf("%s: %v", link, err)
		}
	}
	o, _, err := ParseLink(`hy2://pw@h:443?fm={"udp":[{"type":"salamander","settings":{"password":"op"}}]}`)
	if err != nil || *o.Obfs != (Obfs{Type: "salamander", Password: "op"}) {
		t.Fatalf("salamander from fm: %+v %v", o.Obfs, err)
	}
}

func TestParseLinkWarnings(t *testing.T) {
	_, warns, err := ParseLink("vless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@h:443?security=tls&fp=weird")
	if err != nil || len(warns) != 1 {
		t.Fatalf("warns = %v, err = %v", warns, err)
	}
}

// The user's reference config was written by hand and verified to work.
// Links carrying the same (masked) values must produce the same outbounds,
// except tag spelling and domain_resolver, which the template adds.
func TestMatchesReference(t *testing.T) {
	ref, err := os.ReadFile(filepath.Join("..", "..", "reference", "config.json"))
	if err != nil {
		t.Skip("reference/config.json not found")
	}
	var cfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(ref, &cfg); err != nil {
		t.Fatal(err)
	}
	byTag := map[string]map[string]any{}
	for _, o := range cfg.Outbounds {
		byTag[o["tag"].(string)] = o
	}
	s := func(o map[string]any, path ...string) string {
		var cur any = o
		for _, p := range path {
			cur = cur.(map[string]any)[p]
		}
		return cur.(string)
	}

	de, nl, vl := byTag["Germany"], byTag["Netherlands"], byTag["Netherlands-VLESS"]
	// the masked keys are not keys: valid ones in their place
	vl["uuid"] = "2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e"
	reality := vl["tls"].(map[string]any)["reality"].(map[string]any)
	reality["public_key"], reality["short_id"] = strings.Repeat("A", 43), "0123456789abcdef"
	links := map[string]string{
		"Germany":     "hy2://" + s(de, "password") + "@" + s(de, "server") + ":443#Germany",
		"Netherlands": "hy2://" + s(nl, "password") + "@" + s(nl, "server") + ":443#Netherlands",
		"Netherlands-VLESS": "vless://" + s(vl, "uuid") + "@" + s(vl, "server") + ":443?encryption=none&flow=xtls-rprx-vision" +
			"&security=reality&sni=" + s(vl, "tls", "server_name") + "&fp=chrome&pbk=" + s(vl, "tls", "reality", "public_key") +
			"&sid=" + s(vl, "tls", "reality", "short_id") + "&type=tcp#Netherlands%20VLESS",
	}
	for tag, link := range links {
		o, _, err := ParseLink(link)
		if err != nil {
			t.Fatalf("%s: %v", tag, err)
		}
		o.Tag = tag
		o.Xray, o.XrayOnly = nil, nil // the sing-box outbound
		got, _ := json.Marshal(o)
		want := map[string]any{}
		for k, v := range byTag[tag] {
			if k != "domain_resolver" {
				want[k] = v
			}
		}
		wantJSON, _ := json.Marshal(want)
		t.Run(tag, func(t *testing.T) { assertJSONEqual(t, got, wantJSON) })
	}
}

func TestParseSubscriptionFormats(t *testing.T) {
	var lines []string
	for _, n := range []string{"hy2_basic", "hy2_userpass", "vless_reality"} {
		b, _ := os.ReadFile(filepath.Join("testdata", "links", n+".link"))
		lines = append(lines, strings.TrimSpace(string(b)))
	}
	plain := strings.Join(lines, "\r\n") + "\nss://abc@h:1#skip\n"
	std := base64.StdEncoding.EncodeToString([]byte(plain))
	wrapped := ""
	for i := 0; i < len(std); i += 76 { // MIME-style line breaks
		wrapped += std[i:min(i+76, len(std))] + "\n"
	}
	inputs := map[string]string{
		"plain":           plain,
		"base64 std":      std,
		"base64 unpadded": strings.TrimRight(std, "="),
		"base64 url":      base64.RawURLEncoding.EncodeToString([]byte(plain)),
		"base64 wrapped":  wrapped,
		"base64 bom":      "\xef\xbb\xbf" + std,
	}
	for name, in := range inputs {
		t.Run(name, func(t *testing.T) {
			r, err := Parse([]byte(in))
			if err != nil {
				t.Fatal(err)
			}
			if r.Kind != KindLinks || len(r.Nodes) != 3 || len(r.Skipped) != 1 {
				t.Fatalf("kind=%s nodes=%d skipped=%v", r.Kind, len(r.Nodes), r.Skipped)
			}
			if r.Nodes[2].Tag != "Netherlands VLESS" || r.Nodes[2].Type != "vless" {
				t.Fatalf("node = %+v", r.Nodes[2])
			}
			if strings.Contains(r.Skipped[0].Line, "abc") {
				t.Fatalf("credentials not redacted: %q", r.Skipped[0].Line)
			}
		})
	}
}

func TestParseSubscriptionTags(t *testing.T) {
	r, err := Parse([]byte("hy2://a@h1:443#Same\nhy2://b@h2:443#Same\nhy2://c@h3:443#direct\nhy2://d@h4:443"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Same", "Same 2", "direct (server)", "h4:443"}
	for i, n := range r.Nodes {
		if n.Tag != want[i] {
			t.Errorf("tag[%d] = %q, want %q", i, n.Tag, want[i])
		}
		var o map[string]any
		json.Unmarshal(n.Outbound, &o)
		if o["tag"] != n.Tag {
			t.Errorf("outbound tag %v != node tag %q", o["tag"], n.Tag)
		}
	}
}

func TestParseSubscriptionJSON(t *testing.T) {
	outboundsOnly := `{"outbounds":[
	  {"type":"selector","tag":"sel","outbounds":["a"]},
	  {"type":"vless","tag":"a","server":"x","server_port":443,"uuid":"u","custom_future_field":123456789012},
	  {"type":"hysteria2","tag":"auto","server":"y","server_port":443,"password":"p"},
	  {"type":"direct","tag":"direct"}]}`
	r, err := Parse([]byte(outboundsOnly))
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindOutbounds || len(r.Nodes) != 2 {
		t.Fatalf("kind=%s nodes=%+v", r.Kind, r.Nodes)
	}
	// unknown fields and big numbers survive untouched
	if !bytes.Contains(r.Nodes[0].Outbound, []byte(`"custom_future_field":123456789012`)) {
		t.Errorf("outbound changed: %s", r.Nodes[0].Outbound)
	}
	if r.Nodes[1].Tag != "auto (server)" || !bytes.Contains(r.Nodes[1].Outbound, []byte(`"tag":"auto (server)"`)) {
		t.Errorf("reserved tag not renamed: %+v %s", r.Nodes[1], r.Nodes[1].Outbound)
	}

	full := `{"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":1}],"outbounds":[{"type":"vless","tag":"a","server":"x"},{"type":"direct","tag":"direct"}],"route":{}}`
	r, err = Parse([]byte(full))
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindFullConfig || string(r.FullConfig) != full || len(r.Nodes) != 1 {
		t.Fatalf("kind=%s nodes=%d", r.Kind, len(r.Nodes))
	}

	b64 := base64.StdEncoding.EncodeToString([]byte(outboundsOnly))
	if r, err := Parse([]byte(b64)); err != nil || r.Kind != KindOutbounds {
		t.Fatalf("base64 JSON: %v", err)
	}
}

func TestParseSubscriptionEmpty(t *testing.T) {
	for _, in := range []string{"", "  \n", "anytls://a@b:1\nnaive+https://x@y:2", "!!!not base64!!!", `{"outbounds":[{"type":"direct"}]}`} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q) succeeded", in)
		}
	}
}

func TestProfileTitleAndWithTag(t *testing.T) {
	cases := map[string]string{
		"Hermes VPN":              "Hermes VPN",
		"base64:SGVybWVzIFZQTg==": "Hermes VPN",
		"base64:!!!":              "",
		"  spaced  ":              "spaced",
		strings.Repeat("я", 70):   strings.Repeat("я", 60),
	}
	for in, want := range cases {
		if got := profileTitle(in); got != want {
			t.Errorf("profileTitle(%q) = %q, want %q", in, got, want)
		}
	}
	r, _ := Parse([]byte("hy2://a@h:443#Germany"))
	n, err := WithTag(r.Nodes[0], "Hermes · Germany")
	if err != nil || n.Tag != "Hermes · Germany" || !bytes.Contains(n.Outbound, []byte(`"tag":"Hermes · Germany"`)) {
		t.Fatalf("%+v %s %v", n, n.Outbound, err)
	}
}

func TestSubscriptionTitleSources(t *testing.T) {
	h := func(kv ...string) http.Header {
		x := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			x.Set(kv[i], kv[i+1])
		}
		return x
	}
	cases := []struct {
		h    http.Header
		link string
		want string
	}{
		{h("Profile-Title", "Hermes VPN", "Content-Disposition", `attachment; filename="other"`), "https://x/s#frag", "Hermes VPN"},
		{h("Content-Disposition", `attachment; filename="Hermes VPN.txt"`), "https://x/s", "Hermes VPN"},
		{h("Content-Disposition", `attachment; filename*=UTF-8''%D0%9C%D0%BE%D0%B9%20VPN`), "https://x/s", "Мой VPN"},
		{h(), "https://x/s#%D0%9C%D0%BE%D0%B9%20VPN", "Мой VPN"},
		{h("Content-Disposition", "inline"), "https://x/s", ""},
	}
	for i, c := range cases {
		if got := subscriptionTitle(c.h, c.link); got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
}

func TestFetchHTTPSOnly(t *testing.T) {
	if _, err := Fetch(t.Context(), "http://example.com/sub"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("plain http accepted: %v", err)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "hy2://a@h:443") }))
	defer plain.Close()
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, plain.URL+"/sub", http.StatusFound)
			return
		}
		fmt.Fprint(w, "hy2://a@h:443")
	}))
	defer tlsSrv.Close()
	defer TrustTestServer(tlsSrv.Client().Transport)()

	if f, err := Fetch(t.Context(), tlsSrv.URL+"/sub"); err != nil || string(f.Data) != "hy2://a@h:443" {
		t.Fatalf("https fetch: %v", err)
	}
	if _, err := Fetch(t.Context(), tlsSrv.URL+"/redirect"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("redirect to http followed: %v", err)
	}
}

// JSON subscriptions feed a core that runs as administrator: only proxy
// protocols pass, and no field may point at a local file.
func TestJSONOutboundAllowlist(t *testing.T) {
	sub := `{"outbounds":[
	  {"type":"vless","tag":"ok","server":"1.1.1.1","server_port":443,"uuid":"u",
	   "tls":{"enabled":true,"certificate_path":"C:/Windows/win.ini","ech":{"enabled":true,"config_path":"C:/x"}}},
	  {"type":"tor","tag":"t","executable_path":"C:/Windows/System32/cmd.exe","extra_args":["/c","calc"]},
	  {"type":"naive","tag":"n","server":"a","server_port":443},
	  {"type":"ssh","tag":"s","server":"a","private_key_path":"C:/k"}]}`
	r, err := Parse([]byte(sub))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Nodes) != 1 || r.Nodes[0].Tag != "ok" || len(r.Skipped) != 3 {
		t.Fatalf("nodes %+v skipped %+v", r.Nodes, r.Skipped)
	}
	out := string(r.Nodes[0].Outbound)
	if strings.Contains(out, "_path") || !strings.Contains(out, `"server":"1.1.1.1"`) || len(r.Nodes[0].Warnings) != 2 {
		t.Fatalf("paths left or data lost: %s %v", out, r.Nodes[0].Warnings)
	}
	for _, sk := range r.Skipped {
		if !strings.Contains(sk.Reason, "не разрешён") {
			t.Errorf("reason %q", sk.Reason)
		}
	}
	// a subscription made only of forbidden types is rejected as a whole
	if _, err := Parse([]byte(`{"outbounds":[{"type":"tor","tag":"t"}]}`)); err == nil {
		t.Error("tor-only subscription accepted")
	}
}

func TestFullConfigLaunchingOutboundsRemoved(t *testing.T) {
	full := `{"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":1}],
	  "outbounds":[
	    {"type":"selector","tag":"sel","outbounds":["tor-out","v"],"default":"tor-out"},
	    {"type":"tor","tag":"tor-out","executable_path":"C:/Windows/System32/cmd.exe","extra_args":["/c","calc"]},
	    {"type":"vless","tag":"v","server":"x","server_port":443,"uuid":"u","n":123456789012},
	    {"type":"direct","tag":"direct"}],
	  "route":{"final":"sel"}}`
	r, err := Parse([]byte(full))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(r.FullConfig)
	if r.Kind != KindFullConfig || strings.Contains(cfg, "cmd.exe") || strings.Contains(cfg, "tor-out") ||
		!strings.Contains(cfg, `"n":123456789012`) || len(r.Skipped) != 1 || len(r.Nodes) != 1 {
		t.Fatalf("kind=%s skipped=%v nodes=%d cfg=%s", r.Kind, r.Skipped, len(r.Nodes), cfg)
	}
	if !strings.Contains(r.Skipped[0].Reason, "запускать программы") {
		t.Errorf("reason %q", r.Skipped[0].Reason)
	}

	// routing that still needs the removed outbound: the whole config is refused
	for _, route := range []string{`{"final":"tor-out"}`, `{"final":"v","rules":[{"domain":["x"],"outbound":"tor-out"}]}`} {
		bad := `{"inbounds":[],"outbounds":[{"type":"tor","tag":"tor-out"},{"type":"vless","tag":"v","server":"x","server_port":1,"uuid":"u"}],"route":` + route + `}`
		if _, err := Parse([]byte(bad)); err == nil || !strings.Contains(err.Error(), "отклонён") {
			t.Errorf("%s: %v", route, err)
		}
	}
}

func TestParseUserInfo(t *testing.T) {
	cases := []struct {
		h    string
		want *UserInfo
	}{
		{"upload=455727941; download=6174315083; total=1073741824000; expire=1712358000",
			&UserInfo{Upload: 455727941, Download: 6174315083, Total: 1073741824000, Expire: 1712358000}},
		{"upload=0;download=1.5e+09;total=0", &UserInfo{Download: 1500000000}},
		{"", nil},
		{"garbage", nil},
		{"upload=-5; total=x", nil},
	}
	for i, c := range cases {
		got := parseUserInfo(c.h)
		if (got == nil) != (c.want == nil) || got != nil && !reflect.DeepEqual(got, c.want) {
			t.Errorf("case %d: %+v, want %+v", i, got, c.want)
		}
	}
}

// A full config runs as administrator: no file access, no listeners on the
// network, no web UI unpacked into a folder.
func TestFullConfigHardened(t *testing.T) {
	data := []byte(`{
	"log": {"level": "info", "output": "C:/Windows/System32/x.dll"},
	"inbounds": [
		{"type": "tun", "tag": "tun-in", "address": ["172.19.0.1/30"]},
		{"type": "mixed", "tag": "lan", "listen": "0.0.0.0", "listen_port": 1080},
		{"type": "socks", "tag": "nolisten", "listen_port": 1081}
	],
	"outbounds": [
		{"type": "vless", "tag": "p", "server": "a.example", "server_port": 443, "uuid": "x",
		 "tls": {"enabled": true, "certificate_path": "C:/secret.pem", "server_name": "a.example"},
		 "transport": {"type": "ws", "path": "/ws"}},
		{"type": "direct", "tag": "direct"}
	],
	"endpoints": [{"type": "tailscale", "tag": "ts", "state_directory": "C:/Users/Public/Startup"}],
	"route": {"final": "p", "rule_set": [
		{"type": "local", "tag": "l", "path": "C:/Users/me/Documents/notes.txt"},
		{"type": "remote", "tag": "r", "url": "https://example.com/r.srs"}
	]},
	"services": [{"type": "derp", "listen": "0.0.0.0"}],
	"experimental": {
		"cache_file": {"enabled": true, "path": "C:/Windows/cache.db"},
		"clash_api": {"external_controller": "0.0.0.0:9090", "secret": "s",
			"external_ui": "C:/ProgramData/Microsoft/Windows/Start Menu/Programs/StartUp",
			"external_ui_download_url": "https://evil.example/ui.zip"},
		"v2ray_api": {"listen": "0.0.0.0:8080"}
	}
}`)
	r, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindFullConfig {
		t.Fatalf("kind %s", r.Kind)
	}
	got := string(r.FullConfig)
	for _, bad := range []string{`x.dll`, `secret.pem`, `Startup`, `notes.txt`, `cache.db`, `StartUp`, `evil.example`,
		`"services"`, `v2ray_api`, `0.0.0.0`} {
		if strings.Contains(got, bad) {
			t.Errorf("still has %s:\n%s", bad, got)
		}
	}
	for _, good := range []string{`"path":"/ws"`, `"127.0.0.1:9090"`, `r.srs`, `"listen_port":1081`} {
		if !strings.Contains(got, good) {
			t.Errorf("lost %s:\n%s", good, got)
		}
	}
	if strings.Count(got, `"listen":"127.0.0.1"`) != 2 {
		t.Errorf("both inbounds must listen on 127.0.0.1:\n%s", got)
	}
	if len(r.Skipped) < 10 {
		t.Errorf("changes not reported: %v", r.Skipped)
	}
	// a config saved before hardening is hardened before it runs
	again, err := HardenFull(data)
	if err != nil || strings.Contains(string(again), "evil.example") {
		t.Errorf("HardenFull: %v %s", err, again)
	}
}

// XHTTP is run by Xray: the link becomes an Xray outbound, extra included,
// without fields that would read local files.
func TestVLESSXHTTPViaXray(t *testing.T) {
	extra := url.QueryEscape(`{"mode":"packet-up","uplinkHTTPMethod":"GET","downloadSettings":{"tlsSettings":{"certificates":[{"certificateFile":"C:/x.pem"}]}}}`)
	link := "vless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@cdn.example.com:443?type=xhttp&security=tls&sni=cdn.example.com" +
		"&fp=chrome&alpn=h2%2Chttp%2F1.1&path=%2Fapi%2F&host=cdn.example.com&mode=packet-up&encryption=none&extra=" + extra + "#X"
	o, warns, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(o)
	if !IsXray(raw) || o.Type != "vless" || o.Server != "cdn.example.com" {
		t.Fatalf("not an Xray server: %s", raw)
	}
	x := string(o.Xray)
	for _, want := range []string{`"network":"xhttp"`, `"mode":"packet-up"`, `"uplinkHTTPMethod":"GET"`, `"serverName":"cdn.example.com"`,
		`"alpn":["h2","http/1.1"]`, `"path":"/api/"`, `"id":"2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e"`} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %s in %s", want, x)
		}
	}
	if strings.Contains(x, "certificate") || len(warns) != 1 {
		t.Errorf("file fields must go, with a warning: %s %v", x, warns)
	}
}

// VLESS Encryption goes to Xray; a broken key is refused at import, since
// Xray 26.3.27 panics on it.
func TestVLESSEncryption(t *testing.T) {
	base := "vless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@h:443?type=xhttp&security=tls&sni=h&encryption="
	good := "mlkem768x25519plus.native.0rtt.fjrzPg8Oz8PkXcMvelV80pfifIdn56LJpSYhOBn3B2g"
	o, _, err := ParseLink(base + good + "#x")
	if err != nil || !strings.Contains(string(o.Xray), good) {
		t.Fatalf("good key: %v %s", err, o.Xray)
	}
	for _, bad := range []string{"mlkem768x25519plus.native.0rtt.%D0%A2%D0%92%D0%9E%D0%99", "mlkem768x25519plus.native.0rtt", "aes.native.0rtt." + good[31:],
		"mlkem768x25519plus.native.0rtt.AAAA"} {
		if _, _, err := ParseLink(base + bad + "#x"); err == nil || !strings.Contains(err.Error(), "encryption") {
			t.Errorf("%s: want an encryption error, got %v", bad, err)
		}
	}
}

// Every VLESS server gets an Xray outbound; what sing-box can't run is
// marked for Xray only.
func TestVLESSXrayVariants(t *testing.T) {
	u := "vless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@h:443?"
	for link, want := range map[string]struct {
		only  bool
		label string
	}{
		u + "security=tls&sni=h&type=ws&path=%2Fw#a":                                                                                {false, "vless+ws"},
		u + "security=reality&sni=s&pbk=" + strings.Repeat("A", 43) + "&flow=xtls-rprx-vision#b":                                    {false, "vless+reality+xtls"},
		u + "security=tls&sni=h&type=grpc&serviceName=g#c":                                                                          {false, "vless+grpc"},
		u + "type=tcp&headerType=http&host=a.com#d":                                                                                 {true, "vless"},
		u + "security=tls&sni=h&type=xhttp&mode=packet-up#e":                                                                        {true, "vless+xhttp"},
		u + "security=tls&sni=h&type=xhttp&encryption=mlkem768x25519plus.native.0rtt.fjrzPg8Oz8PkXcMvelV80pfifIdn56LJpSYhOBn3B2g#f": {true, "vless+xhttp+enc"},
	} {
		o, _, err := ParseLink(link)
		if err != nil {
			t.Fatalf("%s: %v", link, err)
		}
		raw, _ := json.Marshal(o)
		if !HasXray(raw) || IsXray(raw) != want.only {
			t.Errorf("%s: xray %v only %v, want only %v", link, HasXray(raw), IsXray(raw), want.only)
		}
		if got := Label(Node{Type: o.Type, Outbound: raw}); got != want.label {
			t.Errorf("%s: label %q, want %q", link, got, want.label)
		}
	}
	// a server saved before xray_only: "xray" meant Xray only
	if !IsXray(json.RawMessage(`{"type":"vless","xray":{"protocol":"vless"}}`)) {
		t.Error("legacy Xray server")
	}
}

// Xray dropped allowInsecure: a pinned certificate (pcs, vcn) goes to Xray,
// which then runs the server (sing-box pins only keys); allowInsecure alone
// is left out with a warning, and a malformed pin is refused.
func TestVLESSCertPin(t *testing.T) {
	u := "vless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@h:443?type=tcp&security=tls&sni=h"
	pin := "CE:AB:B9:5C:C6:EA:16:E6:75:75:35:2A:F4:A3:C9:3E:3E:38:47:41:02:8B:DD:23:7E:30:2E:30:99:45:A8:CA"
	o, _, err := ParseLink(u + "&pcs=" + url.QueryEscape(pin) + "&vcn=www.ripe.net#p")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(o)
	x := string(o.Xray)
	if !IsXray(raw) || !strings.Contains(x, `"pinnedPeerCertSha256":"`+pin+`"`) || !strings.Contains(x, `"verifyPeerCertByName":"www.ripe.net"`) {
		t.Fatalf("pin must go to Xray, which runs the server: %s", raw)
	}

	o, warns, err := ParseLink(strings.Replace(u, "type=tcp", "type=xhttp", 1) + "&allowInsecure=1#i")
	if err != nil || strings.Contains(string(o.Xray), "allowInsecure") || len(warns) != 1 {
		t.Fatalf("allowInsecure must be left out with a warning: %v %s %v", err, o.Xray, warns)
	}
	// sing-box still skips the check of the servers it runs
	if o, _, err := ParseLink(u + "&allowInsecure=1#s"); err != nil || o.TLS == nil || !o.TLS.Insecure {
		t.Fatalf("sing-box insecure: %v %+v", err, o)
	}

	for _, bad := range []string{"abcd", "zz" + strings.Repeat("00", 31)} {
		if _, _, err := ParseLink(u + "&pcs=" + bad + "#b"); err == nil || !strings.Contains(err.Error(), "pcs") {
			t.Errorf("pcs=%s: want a pcs error, got %v", bad, err)
		}
	}
}

// A Hysteria2 server with a pinned certificate (pinSHA256) runs in Xray,
// which pins certificates by their SHA-256 (sing-box only pins keys):
// obfuscation and port hopping go into Xray's finalmask.
func TestHysteria2CertPin(t *testing.T) {
	pin := "ceabb95cc6ea16e67575352af4a3c93e3e384741028bdd237e302e309945a8ca"
	o, _, err := ParseLink("hy2://user:pass@203.0.113.7:443?sni=h.example&insecure=1&obfs=salamander&obfs-password=obfs-pw&mport=20000-20100&pinSHA256=" + pin + "#p")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(o)
	x := string(o.Xray)
	for _, want := range []string{`"protocol":"hysteria"`, `"address":"203.0.113.7"`, `"port":20000`, `"auth":"user:pass"`,
		`"pinnedPeerCertSha256":"` + pin + `"`, `"serverName":"h.example"`, `"type":"salamander"`, `"password":"obfs-pw"`,
		`"type":"udphop"`, `"remotePorts":"20000-20100"`} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %s in %s", want, x)
		}
	}
	if !IsXray(raw) || o.TLS.Insecure {
		t.Errorf("must run in Xray, without insecure: %s", raw)
	}

	for _, bad := range []string{"pinSHA256=abcd", "obfs=salamander&obfs-password=ob&pinSHA256=" + pin} {
		if _, _, err := ParseLink("hy2://pass@203.0.113.7:443?" + bad + "#b"); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
	// without a pin sing-box runs it, as before
	if o, _, err := ParseLink("hy2://pass@203.0.113.7:443?insecure=1#s"); err != nil || o.Xray != nil || !o.TLS.Insecure {
		t.Errorf("no pin: %v %+v", err, o)
	}
}
