package subscription

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

const testUUID = "2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e"

var testKey = strings.Repeat("A", 43) // 32 bytes of base64url

// Values the cores refuse at start (checked with sing-box 1.14.11 and Xray
// 26.12.22) skip that server only: the others of the subscription stay.
func TestBadServerSkippedAlone(t *testing.T) {
	reality := "vless://" + testUUID + "@h:443?security=reality&sni=s&pbk="
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, bad := range []string{
		reality + "short",
		reality + testKey + "&sid=zz",
		reality + testKey + "&sid=abc",
		reality + testKey + "&sid=0123456789abcdef01",
		"vless://" + testUUID + "@h:443?type=xhttp&mode=gun",
		"vless://" + testUUID + "@h:443?type=xhttp&encryption=mlkem768x25519plus.native.5rtt." + testKey,
		"vless://" + testUUID + "@h:443?type=xhttp&encryption=mlkem768x25519plus.native.0rtt.50-0-0." + testKey,
		"vless://" + strings.Repeat("x", 40) + "@h:443?type=xhttp",
		"trojan://p@h:443?type=ws&path=%2Fa%25zz",
		"hy2://p@h:6000-5000",
		"ss://" + b64("2022-blake3-aes-256-gcm:short") + "@h:443",
		"ss://" + b64("aes-256-gcm:p") + "@h:443?plugin=obfs-local%3Bobfs%3Dx",
		"vmess://" + b64(`{"add":"h","port":443,"id":"`+testUUID+`","scy":"aes-128-ctr"}`),
		"tuic://u:p@h:443",
		"wireguard://" + testKey + "%3D@h:51820?publickey=" + testKey + "%3D&address=10.0.0.2&reserved=1,2",
	} {
		r, err := Parse([]byte(bad + "\nhy2://p@good:443#good"))
		if err != nil || len(r.Nodes) != 1 || r.Nodes[0].Tag != "good" || len(r.Skipped) != 1 {
			t.Errorf("%s: %+v, %v", bad, r, err)
		}
	}
}

// Links that are fine but used to be refused or to break a core.
func TestLinkVariants(t *testing.T) {
	parse := func(link string) *Outbound {
		t.Helper()
		o, _, err := ParseLink(link)
		if err != nil {
			t.Fatalf("%s: %v", link, err)
		}
		return o
	}
	o := parse("vless://" + testUUID + "@h:443?security=reality&sni=s&fp=Firefox&spx=a&pbk=" + testKey + "=")
	if o.TLS.Reality.PublicKey != testKey || o.TLS.UTLS.Fingerprint != "firefox" || !strings.Contains(string(o.Xray), `"spiderX":"/a"`) {
		t.Errorf("reality: %+v %s", o.TLS, o.Xray)
	}
	if o = parse("vless://" + testUUID + "@h:443?security=tls&fp=nonsense"); !strings.Contains(string(o.Xray), `"fingerprint":"chrome"`) {
		t.Errorf("fp: %s", o.Xray)
	}
	if o = parse("vless://" + testUUID + "@h:443?security=reality&type=ws&sni=s&pbk=" + testKey); len(o.Xray) != 0 {
		t.Errorf("Xray refuses reality with ws: %s", o.Xray)
	}
	enc := "mlkem768x25519plus.native.0rtt.100-111-1111.75-0-111.50-0-3333." + testKey
	if o = parse("vless://" + testUUID + "@h:443?type=xhttp&encryption=" + enc); !strings.Contains(string(o.Xray), enc) {
		t.Errorf("padding: %s", o.Xray)
	}
	// standard base64 has "/"
	if o = parse("ss://YWVzLTI1Ni1nY206Pz8/@h:443/?a=b"); o.Password != "???" || o.Server != "h" || o.ServerPort != 443 {
		t.Errorf("ss: %+v", o)
	}
	if o = parse("trojan://p@h:443/x@y?a=b"); o.Server != "h" {
		t.Errorf("path: %+v", o)
	}
	// a server by IP behind a CDN, its name only in host
	if o = parse("trojan://p@1.2.3.4:443?type=ws&host=cdn.example"); o.TLS.ServerName != "cdn.example" {
		t.Errorf("host as sni: %+v", o.TLS)
	}
	if o = parse("trojan://p@h.example:443?type=ws&host=cdn.example"); o.TLS.ServerName != "" {
		t.Errorf("host as sni of a named server: %+v", o.TLS)
	}
	o = parse("vless://" + testUUID + `@h:443?type=xhttp&security=tls&extra=` +
		`{"headers":{"Host":"a"},"downloadSettings":{"address":"d","tlsSettings":{"allowInsecure":true}}}`)
	if x := string(o.Xray); strings.Contains(x, "allowInsecure") || strings.Contains(x, "Host") || !strings.Contains(x, `"host":"a"`) {
		t.Errorf("extra: %s", x)
	}
	r, err := Parse([]byte("wireguard://" + testKey + "%3D@h:51820?publickey=" + testKey + "%3D&address=10.0.0.2&reserved=AQID"))
	var e wgEndpoint
	if err != nil || json.Unmarshal(r.Nodes[0].Outbound, &e) != nil || len(e.Peers[0].Reserved) != 3 || e.Peers[0].Reserved[2] != 3 {
		t.Errorf("reserved: %v %+v", err, e)
	}
}

// ech, pqv and fm of a vless:// link: only Xray carries them out.
func TestVLESSXrayOnly(t *testing.T) {
	u := "vless://" + testUUID + "@h.example:443?"
	pqv := base64.RawURLEncoding.EncodeToString(make([]byte, 1952))
	reality := u + "security=reality&sni=s&pbk=" + base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	fm := url.QueryEscape(`{"tcp":[{"type":"fragment","settings":{"packets":"tlshello","lengthRange":"10-20","certificateFile":"C:\\x"}}],"quicParams":{"Debug":true}}`)
	for link, want := range map[string]string{
		u + "security=tls&ech=a.example+https://1.1.1.1/dns-query":                       `"echConfigList":"a.example+https://1.1.1.1/dns-query"`,
		u + "security=tls&ech=" + url.QueryEscape("a.example+https://1.1.1.1/dns-query"): `"echConfigList":"a.example+https://1.1.1.1/dns-query"`,
		u + "security=tls&ech=udp://1.1.1.1":                                             `"echConfigList":"udp://1.1.1.1"`,
		u + "security=tls&ech=AAEC/w==":                                                  `"echConfigList":"AAEC/w=="`,
		reality + "&pqv=" + pqv:                                                          `"mldsa65Verify":"` + pqv + `"`,
		u + "security=tls&fm=" + fm:                                                      `"finalmask":{"tcp":[{"settings":{"lengthRange":"10-20","packets":"tlshello"},"type":"fragment"}]}`,
	} {
		o, _, err := ParseLink(link + "#n")
		if err != nil {
			t.Errorf("%.90s: %v", link, err)
			continue
		}
		if o.XrayOnly == nil || !*o.XrayOnly || !strings.Contains(string(o.Xray), want) {
			t.Errorf("%.90s: want %.90s in %.900s", link, want, o.Xray)
		}
	}
	for _, link := range []string{
		u + "security=tls&ech=zz!", u + "security=tls&ech=ftp://1.1.1.1", u + "security=tls&ech=https://",
		reality + "&pqv=abcd", u + "fm=zz", u + "fm=" + url.QueryEscape(`{"tcp":[null]}`), u + "fm=" + url.QueryEscape(`{"tcp":5}`),
		u + "type=xhttp&security=tls&fm=" + url.QueryEscape(`{"udp":[{"type":"Realm","settings":{}}]}`),
	} {
		if _, _, err := ParseLink(link + "#n"); err == nil {
			t.Errorf("%.90s: taken", link)
		}
	}
	if o, _, err := ParseLink(u + "security=tls#n"); err != nil || *o.XrayOnly {
		t.Errorf("a plain link: %v", err)
	}
	if _, warns, err := ParseLink("trojan://p@h.example:443?security=tls&ech=udp://1.1.1.1#n"); err != nil || len(warns) != 1 {
		t.Errorf("trojan with ech: %v %v", warns, err)
	}
}
