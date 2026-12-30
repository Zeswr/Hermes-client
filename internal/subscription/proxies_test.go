package subscription

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// Links as v2rayN, NekoBox and the panels write them, and the sing-box
// outbounds they must give.
func TestParseProxyLinks(t *testing.T) {
	const u = "2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e"
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	vmessJSON := base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"VM","add":"v.example","port":"443","id":"` + u +
		`","aid":"0","scy":"auto","net":"ws","type":"none","host":"cdn.example","path":"/ws","tls":"tls","sni":"v.example","fp":"chrome"}`))
	cases := map[string]string{
		"socks://user:pass@s.example:1080#S":                 `{"type":"socks","tag":"S","server":"s.example","server_port":1080,"version":"5","username":"user","password":"pass"}`,
		"socks://" + b64("user:pa:ss") + "@s.example:1080#S": `{"type":"socks","tag":"S","server":"s.example","server_port":1080,"version":"5","username":"user","password":"pa:ss"}`,
		"socks5://s.example#S":                               `{"type":"socks","tag":"S","server":"s.example","server_port":1080,"version":"5"}`,
		"socks5://1.2.3.4:1080:user:pa%40ss#S":               `{"type":"socks","tag":"S","server":"1.2.3.4","server_port":1080,"version":"5","username":"user","password":"pa@ss"}`,
		"socks5://1.2.3.4:1080:user:pass":                    `{"type":"socks","tag":"1.2.3.4:1080","server":"1.2.3.4","server_port":1080,"version":"5","username":"user","password":"pass"}`,

		"ss://" + b64("aes-256-gcm:p@ss:w") + "@ss.example:8388#SS":                                                `{"type":"shadowsocks","tag":"SS","server":"ss.example","server_port":8388,"method":"aes-256-gcm","password":"p@ss:w"}`,
		"ss://2022-blake3-aes-128-gcm:MTIzNDU2Nzg5MDEyMzQ1Ng%3D%3D@ss.example:8388#SS":                             `{"type":"shadowsocks","tag":"SS","server":"ss.example","server_port":8388,"method":"2022-blake3-aes-128-gcm","password":"MTIzNDU2Nzg5MDEyMzQ1Ng=="}`,
		"ss://" + base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pw@ss.example:443")) + "#SS":    `{"type":"shadowsocks","tag":"SS","server":"ss.example","server_port":443,"method":"chacha20-ietf-poly1305","password":"pw"}`,
		"ss://" + b64("aes-128-gcm:pw") + "@ss.example:80/?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Da.com#SS": `{"type":"shadowsocks","tag":"SS","server":"ss.example","server_port":80,"method":"aes-128-gcm","password":"pw","plugin":"obfs-local","plugin_opts":"obfs=http;obfs-host=a.com"}`,

		"trojan://pw@t.example:443?sni=t.example#T":                                              `{"type":"trojan","tag":"T","server":"t.example","server_port":443,"password":"pw","tls":{"enabled":true,"server_name":"t.example"}}`,
		"trojan://pw@t.example:443?security=tls&type=ws&path=%2Fws&host=cdn.example&fp=chrome#T": `{"type":"trojan","tag":"T","server":"t.example","server_port":443,"password":"pw","tls":{"enabled":true,"utls":{"enabled":true,"fingerprint":"chrome"}},"transport":{"type":"ws","path":"/ws","headers":{"Host":"cdn.example"}}}`,

		"vmess://" + vmessJSON: `{"type":"vmess","tag":"VM","server":"v.example","server_port":443,"uuid":"` + u + `","security":"auto","tls":{"enabled":true,"server_name":"v.example","utls":{"enabled":true,"fingerprint":"chrome"}},"transport":{"type":"ws","path":"/ws","headers":{"Host":"cdn.example"}}}`,
		"vmess://" + u + "@v.example:80?type=grpc&serviceName=gs#VM": `{"type":"vmess","tag":"VM","server":"v.example","server_port":80,"uuid":"` + u + `","security":"auto","transport":{"type":"grpc","service_name":"gs"}}`,

		"tuic://" + u + ":pw@q.example:443?congestion_control=bbr&udp_relay_mode=native&alpn=h3&sni=q.example#Q": `{"type":"tuic","tag":"Q","server":"q.example","server_port":443,"password":"pw","uuid":"` + u + `","congestion_control":"bbr","udp_relay_mode":"native","tls":{"enabled":true,"server_name":"q.example","alpn":["h3"]}}`,
	}
	for link, want := range cases {
		o, _, err := ParseLink(link)
		if err != nil {
			t.Errorf("%s: %v", link, err)
			continue
		}
		got, _ := json.Marshal(o)
		var g, w any
		_ = json.Unmarshal(got, &g)
		if err := json.Unmarshal([]byte(want), &w); err != nil {
			t.Fatal(err)
		}
		gs, _ := json.Marshal(g)
		ws, _ := json.Marshal(w)
		if string(gs) != string(ws) {
			t.Errorf("%s\n got  %s\n want %s", link, gs, ws)
		}
	}
}

func TestParseProxyLinkErrors(t *testing.T) {
	cases := map[string]string{
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("rc5:pw")) + "@h:1": "метод",
		"ss://YWVzLTI1Ni1nY206cGFzcw@h:8388?plugin=kcptun":                        "плагин",
		"trojan://@h:443":        "нет пароля",
		"vmess://not-base64!":    "vmess",
		"tuic://only-uuid@h:443": "uuid:пароль",
		"tuic://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e:p@h:443?udp_relay_mode=xx": "udp_relay_mode",
	}
	for link, want := range cases {
		if _, _, err := ParseLink(link); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseLink(%q) error = %v, want containing %q", link, err, want)
		}
	}
	// the whole vmess link is base64: the error line must not show it
	if r := redact("vmess://eyJpZCI6InNlY3JldCJ9"); r != "vmess://***" {
		t.Errorf("redact: %q", r)
	}
}

func TestKeepOrder(t *testing.T) {
	ns := func(tags ...string) []Node {
		var out []Node
		for _, t := range tags {
			out = append(out, Node{Tag: t})
		}
		return out
	}
	got := KeepOrder(ns("C", "A", "B"), ns("A", "B", "N", "C", "M"))
	var tags []string
	for _, n := range got {
		tags = append(tags, n.Tag)
	}
	if strings.Join(tags, ",") != "C,A,B,N,M" {
		t.Fatalf("%v", tags)
	}
}
