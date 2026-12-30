package subscription

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"hermes/internal/i18n"
)

// Checks of link parameters the cores refuse at start: all servers share one
// config, so a single bad one would keep every other from connecting. Such a
// link is skipped with its reason instead.

// realityKeys reads pbk (32 bytes of base64url; padding and the standard
// alphabet are put right) and sid (up to 8 bytes of hex).
func realityKeys(l *rawLink) (pbk, sid string, err error) {
	pbk = strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimRight(l.get("pbk"), "="))
	if b, err := base64.RawURLEncoding.DecodeString(pbk); err != nil || len(b) != 32 {
		return "", "", i18n.E("reality: invalid pbk (public key) %q", "reality: неверный pbk (публичный ключ) %q", truncate(l.get("pbk")))
	}
	sid = l.get("sid")
	if b, err := hex.DecodeString(sid); err != nil || len(b) > 8 {
		return "", "", i18n.E("reality: invalid sid (short ID) %q", "reality: неверный sid (short ID) %q", truncate(sid))
	}
	return pbk, sid, nil
}

// isUUID: 32 hex digits, with or without dashes.
func isUUID(s string) bool {
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	return err == nil && len(b) == 16 && len(s) <= 36
}

// fingerprint is fp for a core that knows only the common names; unknown
// ones become chrome.
func fingerprint(l *rawLink) (fp string, warns []string) {
	fp = strings.ToLower(l.get("fp"))
	if fp != "" && !fingerprints[fp] {
		return "chrome", []string{i18n.F("unknown fingerprint fp=%s, using chrome", "отпечаток fp=%s неизвестен, использован chrome", fp)}
	}
	return fp, nil
}

// tlsName is the name in TLS: sni; for a server given by its IP without one,
// the Host of its transport (a CDN's address), as v2rayN takes it. "" = the
// server's address.
func (l *rawLink) tlsName() string {
	if sni := l.get("sni", "peer"); sni != "" || net.ParseIP(l.host) == nil {
		return sni
	}
	host, _, _ := strings.Cut(l.get("host"), ",")
	if host = strings.TrimSpace(host); net.ParseIP(host) != nil || strings.Contains(host, ":") {
		return ""
	}
	return host
}

// checkPath refuses a path sing-box can't read ("%zz").
func checkPath(proto, path string) error {
	p, _, _ := strings.Cut(path, "?")
	if _, err := url.PathUnescape(p); err != nil {
		return i18n.E("%s: invalid path %q", "%s: неверный path %q", proto, truncate(path))
	}
	return nil
}

// checkSS2022 checks the keys of a 2022 method: base64 of 16 or 32 bytes,
// several (a server's and a user's) separated by ":".
func checkSS2022(method, password string) error {
	size := 32
	if strings.Contains(method, "aes-128") {
		size = 16
	}
	for _, k := range strings.Split(password, ":") {
		if b, err := base64.StdEncoding.DecodeString(k); err != nil || len(b) != size {
			return i18n.E("shadowsocks: %s needs a base64 key of %d bytes", "shadowsocks: для %s нужен ключ base64 длиной %d байт", method, size)
		}
	}
	return nil
}

// vlessPadding checks the padding of VLESS Encryption as Xray does:
// "probability-min-max" lengths and gaps in turn.
func vlessPadding(parts []string) bool {
	total := 0
	for i, p := range parts {
		x := strings.Split(p, "-")
		if len(x) != 3 {
			return false
		}
		var y [3]int
		for j, s := range x {
			n, err := strconv.Atoi(s)
			if err != nil {
				return false
			}
			y[j] = n
		}
		if i == 0 && (y[0] < 100 || y[1] < 35 || y[2] < 35) {
			return false
		}
		if i%2 == 0 {
			total += max(y[1], y[2])
		}
	}
	return total <= 18+65535
}

// DownloadSettings is the separate download server of an XHTTP outbound of
// Xray's (extra.downloadSettings: address, port and stream settings of its
// own); nil without one.
func DownloadSettings(xray map[string]any) map[string]any {
	stream, _ := xray["streamSettings"].(map[string]any)
	x, _ := stream["xhttpSettings"].(map[string]any)
	extra, _ := x["extra"].(map[string]any)
	d, _ := extra["downloadSettings"].(map[string]any)
	return d
}

// DropInsecure removes allowInsecure from stream settings: Xray refuses to
// start with it.
func DropInsecure(stream map[string]any) (dropped, was bool) {
	tls, _ := stream["tlsSettings"].(map[string]any)
	v, ok := tls["allowInsecure"]
	if ok {
		delete(tls, "allowInsecure")
	}
	on, _ := v.(bool)
	return ok, on
}

// xrayOnly names the first parameter of a vless:// link that only Xray
// carries out; "" if sing-box can do all of it.
func (l *rawLink) xrayOnly() string {
	switch {
	case l.get("ech") != "" && l.get("security") == "tls":
		return "ech"
	case l.get("pqv") != "" && l.get("security") == "reality":
		return "pqv"
	case l.get("fm") != "":
		return "fm"
	}
	return ""
}

// echConfig checks ech, as Xray takes it: the ECH config in base64, or the
// DNS server to ask for it, "[name+]https://…" (h2c://, udp://). "" for none.
func echConfig(l *rawLink) (string, error) {
	ech := strings.ReplaceAll(l.get("ech"), " ", "+") // a "+" not escaped in the link
	if ech == "" {
		return "", nil
	}
	bad := i18n.E("vless: invalid ech %q", "vless: неверный ech %q", truncate(ech))
	if !strings.Contains(ech, "://") {
		if b, err := base64.StdEncoding.DecodeString(ech); err != nil || len(b) < 4 {
			return "", bad
		}
		return ech, nil
	}
	name, server, named := strings.Cut(ech, "+")
	if !named {
		name, server = l.tlsName(), ech
		if name == "" {
			name = l.host
		}
	}
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" || name == "" || net.ParseIP(name) != nil {
		return "", bad
	}
	switch u.Scheme {
	case "https", "h2c", "udp":
		return ech, nil
	}
	return "", bad
}

// The masks of finalmask that change the traffic to the server. The others
// (realm, turn, xdns, xicmp) send it to addresses of their own, which would
// bypass the chain the server is in.
var maskTypes = map[string]map[string]bool{
	"tcp": {"filter": true, "header-custom": true, "proxy-protocol": true, "fragment": true, "sudoku": true, "xmc": true},
	"udp": {"filter": true, "header-custom": true, "mkcp-legacy": true, "noise": true, "salamander": true, "sudoku": true, "udphop": true},
}

// finalMask reads fm, Xray's "finalmask" in JSON; nil for none. What is
// inside a mask is left for Xray to check: a server it refuses is left out.
func finalMask(raw string) (map[string]any, error) {
	if raw == "" {
		return nil, nil
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return nil, i18n.E("vless: invalid fm (finalmask): %w", "vless: неверный fm (finalmask): %w", err)
	}
	xraySafe(in)
	out := map[string]any{}
	for k, v := range in {
		switch k = strings.ToLower(k); k {
		case "tcp", "udp":
			list, ok := v.([]any)
			if !ok && v != nil {
				return nil, i18n.E("vless: invalid fm (finalmask): %w", "vless: неверный fm (finalmask): %w", errors.New(k))
			}
			for _, m := range list {
				mask, _ := m.(map[string]any)
				if typ, _ := mask["type"].(string); !maskTypes[k][strings.ToLower(typ)] {
					return nil, i18n.E("vless: finalmask %s (%s) is not supported", "vless: finalmask %s (%s) не поддерживается", truncate(typ), k)
				}
			}
			if len(list) > 0 {
				out[k] = list
			}
		case "quicparams":
			q, _ := v.(map[string]any)
			for name := range q {
				if strings.EqualFold(name, "debug") {
					delete(q, name)
				}
			}
			if len(q) > 0 {
				out["quicParams"] = q
			}
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// ECHServer is the DNS server the TLS of stream settings asks for the ECH
// config: "https://1.1.1.1/dns-query"; "" when it asks none.
func ECHServer(stream map[string]any) string {
	tls, _ := stream["tlsSettings"].(map[string]any)
	ech, _ := tls["echConfigList"].(string)
	if !strings.Contains(ech, "://") {
		return ""
	}
	if _, server, ok := strings.Cut(ech, "+"); ok {
		return server
	}
	return ech
}
