package subscription

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"hermes/internal/i18n"
)

// Share links of the protocols sing-box runs itself: socks, shadowsocks,
// trojan, vmess, tuic. Formats as v2rayN, NekoBox, Hiddify and the panels
// (3x-ui, Marzban, Remnawave) write them.

// parseEncodedLink handles links whose body is base64, which splitLink would
// cut at "/" and "@": vmess://<base64 JSON> (v2rayN) and the legacy
// ss://<base64 method:password@host:port>. ok is false for other links.
func parseEncodedLink(link string) (o *Outbound, warns []string, err error, ok bool) {
	scheme, rest, found := strings.Cut(link, "://")
	if !found {
		return nil, nil, nil, false
	}
	body, frag, _ := strings.Cut(rest, "#")
	name := ""
	if frag != "" {
		if name, err = url.PathUnescape(frag); err != nil {
			name = frag
		}
		name = strings.TrimSpace(name)
	}
	switch strings.ToLower(scheme) {
	case "vmess":
		if strings.Contains(body, "@") {
			return nil, nil, nil, false // vmess://uuid@host:port?… (the standard form)
		}
		data, err := decodeBase64([]byte(body))
		if err != nil {
			return nil, nil, i18n.E("vmess: the link is neither base64 JSON nor uuid@host: %w",
				"vmess: ссылка не base64 JSON и не uuid@host: %w", err), true
		}
		o, warns, err := parseVMessJSON(data, name)
		return o, warns, err, true
	case "ss":
		head, _, _ := strings.Cut(body, "?")
		head = strings.TrimSuffix(head, "/")
		if strings.Contains(head, "@") {
			return nil, nil, nil, false // SIP002
		}
		data, err := decodeBase64([]byte(head))
		if err != nil {
			return nil, nil, i18n.E("shadowsocks: invalid base64: %w", "shadowsocks: неверный base64: %w", err), true
		}
		// method:password@host:port; the password may hold ":" and "@"
		cred, addr := string(data), ""
		if i := strings.LastIndexByte(cred, '@'); i >= 0 {
			cred, addr = cred[:i], cred[i+1:]
		}
		method, password, _ := strings.Cut(cred, ":")
		l, err := splitLink("ss://x@" + addr)
		if err != nil {
			return nil, nil, err, true
		}
		l.name = name
		o, warns, err := shadowsocks(l, method, password)
		return o, warns, err, true
	}
	return nil, nil, nil, false
}

// socks://user:pass@host:port, socks://base64(user:pass)@host:port as
// v2rayN writes it, or socks5://host:port:user:pass as proxy shops do.
func parseSocks(l *rawLink) (*Outbound, []string, error) {
	if l.user == "" && strings.Count(l.host, ":") == 2 && net.ParseIP(l.host) == nil {
		// splitLink cut host:port:user at the last ":", leaving pass as the port
		host, port, user := l.host[:strings.IndexByte(l.host, ':')], "", ""
		rest := l.host[len(host)+1:]
		port, user, _ = strings.Cut(rest, ":")
		if _, err := parsePort(port); err == nil {
			pass, err := url.PathUnescape(l.port)
			if err != nil {
				pass = l.port
			}
			if user, err = url.PathUnescape(user); err == nil {
				l.host, l.port, l.user, l.pass, l.hasPass = host, port, user, pass, true
			}
		}
	}
	port, err := parsePort(cmpOr(l.port, "1080"))
	if err != nil {
		return nil, nil, err
	}
	o := &Outbound{Type: "socks", Tag: l.tag(), Server: l.host, ServerPort: port, Version: "5"}
	user, pass := l.user, l.pass
	if !l.hasPass && user != "" {
		if data, err := decodeBase64([]byte(user)); err == nil {
			if u, p, ok := strings.Cut(string(data), ":"); ok {
				user, pass = u, p
			}
		}
	}
	o.Username, o.Password = user, pass
	return o, nil, nil
}

// SIP002: ss://base64(method:password)@host:port/?plugin=…, or with
// method:password in clear (2022 methods: the key is base64 itself).
func parseShadowsocks(l *rawLink) (*Outbound, []string, error) {
	method, password := l.user, l.pass
	if !l.hasPass {
		data, err := decodeBase64([]byte(l.user))
		if err != nil {
			return nil, nil, i18n.E("shadowsocks: invalid user info: %w", "shadowsocks: неверные данные пользователя: %w", err)
		}
		method, password, _ = strings.Cut(string(data), ":")
	}
	return shadowsocks(l, method, password)
}

var ssMethods = map[string]bool{
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true, "2022-blake3-chacha20-poly1305": true,
	"aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true, "none": true,
	"aes-128-ctr": true, "aes-192-ctr": true, "aes-256-ctr": true,
	"aes-128-cfb": true, "aes-192-cfb": true, "aes-256-cfb": true,
	"rc4-md5": true, "chacha20-ietf": true, "xchacha20": true,
}

func shadowsocks(l *rawLink, method, password string) (*Outbound, []string, error) {
	method = strings.ToLower(method)
	switch method { // Xray's names of them
	case "chacha20-poly1305":
		method = "chacha20-ietf-poly1305"
	case "xchacha20-poly1305":
		method = "xchacha20-ietf-poly1305"
	}
	if !ssMethods[method] {
		return nil, nil, i18n.E("shadowsocks: method %q is not supported", "shadowsocks: метод %q не поддерживается", method)
	}
	if password == "" && method != "none" {
		return nil, nil, errors.New(i18n.T("shadowsocks: the link has no password", "shadowsocks: в ссылке нет пароля"))
	}
	if strings.HasPrefix(method, "2022-") {
		if err := checkSS2022(method, password); err != nil {
			return nil, nil, err
		}
	}
	port, err := parsePort(l.port)
	if err != nil {
		return nil, nil, err
	}
	o := &Outbound{Type: "shadowsocks", Tag: l.tag(), Server: l.host, ServerPort: port, Method: method, Password: password}
	// plugin=obfs-local;obfs=http;obfs-host=… (SIP003)
	if p := l.get("plugin"); p != "" {
		name, opts, _ := strings.Cut(p, ";")
		switch name {
		case "obfs-local", "simple-obfs":
			name = "obfs-local"
			for _, v := range strings.Split(opts, ";") {
				if m, ok := strings.CutPrefix(v, "obfs="); ok && m != "http" && m != "tls" {
					return nil, nil, i18n.E("shadowsocks: obfs=%s is not supported", "shadowsocks: obfs=%s не поддерживается", m)
				}
			}
		case "v2ray-plugin":
		default:
			return nil, nil, i18n.E("shadowsocks: plugin %q is not supported", "shadowsocks: плагин %q не поддерживается", name)
		}
		o.Plugin, o.PluginOpts = name, opts
	}
	return o, nil, nil
}

// trojan://password@host:port?security=tls&sni=…&type=ws&path=…: TLS unless
// security says otherwise.
func parseTrojan(l *rawLink) (*Outbound, []string, error) {
	password := l.user
	if l.hasPass {
		password = l.user + ":" + l.pass
	}
	if password == "" {
		return nil, nil, errors.New(i18n.T("trojan: the link has no password", "trojan: в ссылке нет пароля"))
	}
	port, err := parsePort(cmpOr(l.port, "443"))
	if err != nil {
		return nil, nil, err
	}
	o := &Outbound{Type: "trojan", Tag: l.tag(), Server: l.host, ServerPort: port, Password: password}
	tls, warns, err := v2rayTLS(l, "trojan", cmpOr(l.get("security"), "tls"))
	if err != nil {
		return nil, nil, err
	}
	if t, err := v2rayTransport(l, "trojan"); err != nil {
		return nil, nil, err
	} else {
		o.TLS, o.Transport = tls, t
	}
	return o, warns, nil
}

// vmess://uuid@host:port?type=…&security=tls (the standard form).
func parseVMess(l *rawLink) (*Outbound, []string, error) {
	port, err := parsePort(l.port)
	if err != nil {
		return nil, nil, err
	}
	return vmess(l, l.user, port, l.get("encryption", "scy"), 0)
}

func vmess(l *rawLink, uuid string, port int, cipher string, alterID int) (*Outbound, []string, error) {
	if uuid == "" {
		return nil, nil, errors.New(i18n.T("vmess: the link has no uuid", "vmess: в ссылке нет uuid"))
	}
	switch cipher = strings.ToLower(cipher); cipher {
	case "":
		cipher = "auto"
	case "auto", "none", "zero", "aes-128-gcm", "chacha20-poly1305":
	default:
		return nil, nil, i18n.E("vmess: cipher %q is not supported", "vmess: шифр %q не поддерживается", cipher)
	}
	o := &Outbound{Type: "vmess", Tag: l.tag(), Server: l.host, ServerPort: port, UUID: uuid, Security: cipher, AlterID: alterID}
	tls, warns, err := v2rayTLS(l, "vmess", l.get("security"))
	if err != nil {
		return nil, nil, err
	}
	t, err := v2rayTransport(l, "vmess")
	if err != nil {
		return nil, nil, err
	}
	o.TLS, o.Transport = tls, t
	return o, warns, nil
}

// parseVMessJSON reads v2rayN's vmess link: base64 of
// {"ps":name,"add":host,"port":443,"id":uuid,"aid":0,"scy":"auto",
// "net":"ws","type":"none","host":"","path":"","tls":"tls","sni":"","alpn":"","fp":""}.
func parseVMessJSON(data []byte, name string) (*Outbound, []string, error) {
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, nil, i18n.E("vmess: invalid JSON: %w", "vmess: неверный JSON: %w", err)
	}
	str := func(k string) string {
		switch x := v[k].(type) {
		case string:
			return strings.TrimSpace(x)
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
		return ""
	}
	port, err := parsePort(str("port"))
	if err != nil {
		return nil, nil, err
	}
	aid, _ := strconv.Atoi(cmpOr(str("aid"), "0"))
	// the same parameters as the standard link, so TLS and transports match
	q := url.Values{}
	set := func(k, val string) {
		if val != "" {
			q.Set(k, val)
		}
	}
	set("type", str("net"))
	set("headerType", str("type"))
	set("host", str("host"))
	set("path", str("path"))
	set("security", str("tls"))
	set("sni", str("sni"))
	set("alpn", str("alpn"))
	set("fp", str("fp"))
	set("allowInsecure", str("allowInsecure"))
	if str("net") == "grpc" {
		set("serviceName", str("path"))
	}
	l := &rawLink{scheme: "vmess", host: str("add"), port: str("port"), query: q, name: cmpOr(name, str("ps"))}
	if l.host == "" {
		return nil, nil, errors.New(i18n.T("the link has no server address", "в ссылке нет адреса сервера"))
	}
	return vmess(l, str("id"), port, str("scy"), aid)
}

// tuic://uuid:password@host:port?congestion_control=bbr&udp_relay_mode=native&alpn=h3&sni=…
func parseTUIC(l *rawLink) (*Outbound, []string, error) {
	if l.user == "" || l.pass == "" {
		return nil, nil, errors.New(i18n.T("tuic: the link needs uuid:password", "tuic: в ссылке нужен uuid:пароль"))
	}
	if !isUUID(l.user) {
		return nil, nil, i18n.E("tuic: invalid uuid %q", "tuic: неверный uuid %q", truncate(l.user))
	}
	port, err := parsePort(cmpOr(l.port, "443"))
	if err != nil {
		return nil, nil, err
	}
	o := &Outbound{Type: "tuic", Tag: l.tag(), Server: l.host, ServerPort: port, UUID: l.user, Password: l.pass}
	switch cc := l.get("congestion_control", "congestion"); cc {
	case "", "cubic", "new_reno", "bbr":
		o.Congestion = cc
	default:
		return nil, nil, i18n.E("tuic: congestion_control %q is not supported", "tuic: congestion_control %q не поддерживается", cc)
	}
	switch m := l.get("udp_relay_mode"); m {
	case "", "native", "quic":
		o.UDPRelay = m
	default:
		return nil, nil, i18n.E("tuic: udp_relay_mode %q is not supported", "tuic: udp_relay_mode %q не поддерживается", m)
	}
	o.TLS = &TLS{Enabled: true, ServerName: l.get("sni", "peer"),
		Insecure: isTrue(l.get("allow_insecure", "allowInsecure", "insecure"))}
	if a := l.get("alpn"); a != "" {
		o.TLS.ALPN = strings.Split(a, ",")
	}
	return o, nil, nil
}
