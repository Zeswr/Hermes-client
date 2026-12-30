package subscription

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"hermes/internal/i18n"
)

// ErrUnsupportedScheme marks links of protocols the client does not handle yet;
// such lines are skipped, not treated as a broken subscription.
var ErrUnsupportedScheme error = errUnsupported{}

type errUnsupported struct{}

func (errUnsupported) Error() string {
	return i18n.T("unsupported protocol", "протокол не поддерживается")
}

// ParseLink converts one share link into a sing-box outbound.
// Warnings describe parameters that were ignored.
func ParseLink(link string) (*Outbound, []string, error) {
	link = strings.TrimSpace(link)
	if o, warns, err, ok := parseEncodedLink(link); ok {
		return o, warns, err
	}
	l, err := splitLink(link)
	if err != nil {
		return nil, nil, err
	}
	switch l.scheme {
	case "hy2", "hysteria2":
		return parseHysteria2(l)
	case "vless":
		return parseVLESS(l)
	case "socks", "socks5", "socks5h":
		return parseSocks(l)
	case "ss":
		return parseShadowsocks(l)
	case "trojan":
		return parseTrojan(l)
	case "vmess":
		return parseVMess(l)
	case "tuic":
		return parseTUIC(l)
	default:
		return nil, nil, fmt.Errorf("%w: %s://", ErrUnsupportedScheme, l.scheme)
	}
}

type rawLink struct {
	scheme  string
	user    string
	pass    string
	hasPass bool
	host    string
	port    string // may be a list/range for hysteria2: "443,5000-6000"
	query   url.Values
	name    string
}

// splitLink parses scheme://user:pass@host:port/?query#name by hand:
// net/url rejects multi-port authorities used for port hopping.
func splitLink(s string) (*rawLink, error) {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || scheme == "" {
		return nil, i18n.E("not a link: %q", "не похоже на ссылку: %q", truncate(s))
	}
	l := &rawLink{scheme: strings.ToLower(scheme)}

	rest, frag, _ := strings.Cut(rest, "#")
	if frag != "" {
		name, err := url.PathUnescape(frag)
		if err != nil {
			name = frag
		}
		l.name = strings.TrimSpace(name)
	}
	rest, rawQuery, _ := strings.Cut(rest, "?")
	q, err := parseQuery(rawQuery)
	if err != nil {
		return nil, err
	}
	l.query = q
	// the path goes, but not a "/" of a key or password before the "@"
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		at := 0
		if !strings.Contains(rest[:i], "@") {
			at = strings.LastIndexByte(rest, '@') + 1
		}
		if i = strings.IndexByte(rest[at:], '/'); i >= 0 {
			rest = rest[:at+i]
		}
	}

	if i := strings.LastIndexByte(rest, '@'); i >= 0 {
		user, pass, hasPass := strings.Cut(rest[:i], ":")
		if l.user, err = url.PathUnescape(user); err != nil {
			return nil, i18n.E("login in the link: %w", "логин в ссылке: %w", err)
		}
		if l.pass, err = url.PathUnescape(pass); err != nil {
			return nil, i18n.E("password in the link: %w", "пароль в ссылке: %w", err)
		}
		l.hasPass = hasPass
		rest = rest[i+1:]
	}

	if strings.HasPrefix(rest, "[") {
		j := strings.IndexByte(rest, ']')
		if j < 0 {
			return nil, i18n.E("invalid IPv6 address: %q", "неверный IPv6-адрес: %q", rest)
		}
		l.host = rest[1:j]
		l.port = strings.TrimPrefix(rest[j+1:], ":")
	} else if i := strings.LastIndexByte(rest, ':'); i >= 0 {
		l.host, l.port = rest[:i], rest[i+1:]
	} else {
		l.host = rest
	}
	if l.host == "" {
		return nil, errors.New(i18n.T("the link has no server address", "в ссылке нет адреса сервера"))
	}
	return l, nil
}

// parseQuery is url.ParseQuery without "+" → space: keys and passwords
// in share links often contain a literal "+".
func parseQuery(raw string) (url.Values, error) {
	v := url.Values{}
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		k, val, _ := strings.Cut(pair, "=")
		k, err := url.PathUnescape(k)
		if err != nil {
			return nil, i18n.E("link parameter %q: %w", "параметр ссылки %q: %w", truncate(pair), err)
		}
		if val, err = url.PathUnescape(val); err != nil {
			return nil, i18n.E("link parameter %q: %w", "параметр ссылки %q: %w", truncate(pair), err)
		}
		v.Add(k, val)
	}
	return v, nil
}

func (l *rawLink) tag() string {
	if l.name != "" {
		return l.name
	}
	return net.JoinHostPort(l.host, l.port)
}

func (l *rawLink) get(keys ...string) string {
	for _, k := range keys {
		if v := l.query.Get(k); v != "" {
			return v
		}
	}
	return ""
}

func parsePort(s string) (int, error) {
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, i18n.E("invalid port %q", "неверный порт %q", s)
	}
	return p, nil
}

func isTrue(s string) bool {
	switch strings.ToLower(s) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// hysteria2://auth@host:port/?sni=&insecure=1&obfs=salamander&obfs-password=&mport=#name
// https://v2.hysteria.network/docs/developers/URI-Scheme/
func parseHysteria2(l *rawLink) (*Outbound, []string, error) {
	var warns []string
	o := &Outbound{Type: "hysteria2", Tag: l.tag(), Server: l.host}

	// auth is the whole userinfo; for userpass servers it is "user:pass"
	o.Password = l.user
	if l.hasPass {
		o.Password = l.user + ":" + l.pass
	}
	if o.Password == "" {
		return nil, nil, errors.New(i18n.T("hysteria2: the link has no password", "hysteria2: в ссылке нет пароля"))
	}

	ports := l.port
	if mp := l.get("mport"); mp != "" {
		ports = mp
	}
	if ports == "" {
		ports = "443"
	}
	if strings.ContainsAny(ports, ",-") {
		for _, part := range strings.Split(ports, ",") {
			lo, hi, isRange := strings.Cut(strings.TrimSpace(part), "-")
			if !isRange {
				hi = lo
			}
			a, err := parsePort(lo)
			if err != nil {
				return nil, nil, err
			}
			b, err := parsePort(hi)
			if err != nil {
				return nil, nil, err
			}
			if a > b {
				return nil, nil, i18n.E("invalid port %q", "неверный порт %q", part)
			}
			if o.ServerPort == 0 {
				o.ServerPort = a
			}
			o.ServerPorts = append(o.ServerPorts, fmt.Sprintf("%d:%d", a, b))
		}
	} else {
		p, err := parsePort(ports)
		if err != nil {
			return nil, nil, err
		}
		o.ServerPort = p
	}

	// obfs=salamander|gecko&obfs-password=…, or Xray's fm (finalmask)
	obfs, password, size := l.get("obfs"), l.get("obfs-password", "obfsParam"), l.get("obfs-packet-size")
	if raw := l.get("fm"); raw != "" && (obfs == "" || obfs == "none") {
		var err error
		if obfs, password, size, err = finalMaskObfs(raw); err != nil {
			return nil, nil, err
		}
	}
	switch obfs {
	case "", "none":
	case "salamander", "gecko":
		if password == "" {
			return nil, nil, i18n.E("hysteria2: obfs=%s without obfs-password", "hysteria2: obfs=%s без obfs-password", obfs)
		}
		o.Obfs = &Obfs{Type: obfs, Password: password}
		if obfs == "gecko" && size != "" {
			lo, hi, err := packetSize(size)
			if err != nil {
				return nil, nil, err
			}
			o.Obfs.MinPacketSize, o.Obfs.MaxPacketSize = lo, hi
		}
	default:
		return nil, nil, i18n.E("hysteria2: unknown obfs %q", "hysteria2: неизвестный obfs %q", obfs)
	}

	o.TLS = &TLS{Enabled: true, ServerName: l.get("sni", "peer"), Insecure: isTrue(l.get("insecure", "allowInsecure"))}
	// a certificate pinned by its SHA-256: sing-box pins only keys, Xray runs
	// the server
	if pin := l.get("pinSHA256", "pcs"); pin != "" {
		pcs, err := certPins(pin)
		if err != nil {
			return nil, nil, err
		}
		x, err := xrayHysteria2(o, pcs)
		if err != nil {
			return nil, nil, err
		}
		only := true
		o.Xray, o.XrayOnly = x, &only
		o.TLS.Insecure = false
	}
	return o, warns, nil
}

// finalMaskObfs reads the obfuscation of Xray's share links (fm, its
// "finalmask"): Salamander, and Gecko, which Xray writes as Salamander with
// a packet size.
// {"udp":[{"type":"salamander","settings":{"password":"…","packetSize":"512-1200"}}]}
func finalMaskObfs(raw string) (typ, password, size string, err error) {
	var m struct {
		UDP []struct {
			Type     string `json:"type"`
			Settings struct {
				Password   string          `json:"password"`
				PacketSize json.RawMessage `json:"packetSize"`
			} `json:"settings"`
		} `json:"udp"`
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return "", "", "", i18n.E("hysteria2: invalid fm (finalmask): %w", "hysteria2: неверный fm (finalmask): %w", err)
	}
	if len(m.UDP) == 0 {
		return "", "", "", nil
	}
	if len(m.UDP) > 1 || m.UDP[0].Type != "salamander" {
		var types []string
		for _, u := range m.UDP {
			types = append(types, u.Type)
		}
		return "", "", "", i18n.E("hysteria2: finalmask %s is not supported (only salamander and gecko)",
			"hysteria2: finalmask %s не поддерживается (только salamander и gecko)", strings.Join(types, "+"))
	}
	u := m.UDP[0]
	if ps := strings.Trim(string(u.Settings.PacketSize), `"`); ps != "" && ps != "0" {
		return "gecko", u.Settings.Password, ps, nil
	}
	return "salamander", u.Settings.Password, "", nil
}

// packetSize reads Gecko's packet size: "512-1200" (min-max) or "1200".
func packetSize(s string) (lo, hi int, err error) {
	a, b, isRange := strings.Cut(s, "-")
	if !isRange {
		b = a
	}
	lo, err1 := strconv.Atoi(strings.TrimSpace(a))
	hi, err2 := strconv.Atoi(strings.TrimSpace(b))
	if err1 != nil || err2 != nil || lo <= 0 || hi < lo || hi > 2048 {
		return 0, 0, i18n.E("hysteria2: invalid gecko packet size %q", "hysteria2: неверный размер пакета gecko %q", s)
	}
	return lo, hi, nil
}

var fingerprints = map[string]bool{
	"chrome": true, "firefox": true, "edge": true, "safari": true, "360": true, "qq": true,
	"ios": true, "android": true, "random": true, "randomized": true,
}

// vless://uuid@host:port?encryption=none&flow=&security=tls|reality&sni=&fp=&pbk=&sid=&type=tcp#name
// https://github.com/XTLS/Xray-core/discussions/716
func parseVLESS(l *rawLink) (*Outbound, []string, error) {
	if l.user == "" {
		return nil, nil, errors.New(i18n.T("vless: the link has no uuid", "vless: в ссылке нет uuid"))
	}
	port, err := parsePort(l.port)
	if err != nil {
		return nil, nil, err
	}
	enc := l.get("encryption")
	if enc == "none" {
		enc = ""
	}
	if enc != "" {
		if err := checkVLESSEncryption(enc); err != nil {
			return nil, nil, err
		}
	}
	x, xWarns, xErr := xrayVLESS(l, l.host, port, l.user, l.get("flow"), enc)
	var o *Outbound
	var warns []string
	switch {
	case enc != "":
		err = i18n.E("vless: encryption=%s is not supported by sing-box", "vless: encryption=%s не поддерживается sing-box", truncate(enc))
	case l.xrayOnly() != "":
		err = i18n.E("vless: %s is not supported by sing-box", "vless: %s не поддерживается sing-box", l.xrayOnly())
	case l.get("pcs", "pinnedPeerCertSha256") != "":
		// a certificate trusted by its SHA-256: sing-box pins only keys
		err = errors.New(i18n.T("vless: pcs (certificate pin) is not supported by sing-box", "vless: pcs (закреплённый сертификат) не поддерживается sing-box"))
	default:
		o, warns, err = singboxVLESS(l, port)
	}
	switch {
	case err == nil: // sing-box can; Xray too when the user picks it
		if xErr == nil {
			o.Xray, o.XrayOnly = x, new(bool)
		}
		return o, warns, nil
	case xErr == nil: // only Xray can
		only := true
		return &Outbound{Type: "vless", Tag: l.tag(), Server: l.host, ServerPort: port, UUID: l.user,
			Xray: x, XrayOnly: &only}, xWarns, nil
	default: // Xray can more: what stops it is the reason
		return nil, nil, xErr
	}
}

// singboxVLESS is the sing-box outbound of a vless:// link.
func singboxVLESS(l *rawLink, port int) (*Outbound, []string, error) {
	var warns []string
	o := &Outbound{Type: "vless", Tag: l.tag(), Server: l.host, ServerPort: port, UUID: l.user}
	switch flow := l.get("flow"); flow {
	case "":
	case "xtls-rprx-vision":
		o.Flow = flow
	default:
		return nil, nil, i18n.E("vless: flow %q is not supported by sing-box", "vless: flow %q не поддерживается sing-box", flow)
	}

	tls, tlsWarns, err := v2rayTLS(l, "vless", l.get("security"))
	if err != nil {
		return nil, nil, err
	}
	o.TLS, warns = tls, append(warns, tlsWarns...)

	t, err := v2rayTransport(l, "vless")
	if err != nil {
		return nil, nil, err
	}
	o.Transport = t
	return o, warns, nil
}

// v2rayTLS is the TLS of V2Ray-style links (vless, trojan, vmess): sec is
// "", "none", "tls" or "reality".
func v2rayTLS(l *rawLink, proto, sec string) (*TLS, []string, error) {
	fp, warns := fingerprint(l)
	for _, k := range []string{"ech", "pqv", "fm"} { // VLESS with one goes through Xray
		if l.get(k) != "" {
			warns = append(warns, i18n.F("%s is used only with VLESS", "%s используется только с VLESS", k))
		}
	}
	var alpn []string
	if a := l.get("alpn"); a != "" {
		alpn = strings.Split(a, ",")
	}
	switch sec {
	case "", "none":
		return nil, warns, nil
	case "tls":
		t := &TLS{Enabled: true, ServerName: l.tlsName(), Insecure: isTrue(l.get("allowInsecure", "insecure")), ALPN: alpn}
		if fp != "" {
			t.UTLS = &UTLS{Enabled: true, Fingerprint: fp}
		}
		return t, warns, nil
	case "reality":
		if l.get("pbk") == "" {
			return nil, nil, i18n.E("%s: reality without pbk (public key)", "%s: reality без pbk (публичного ключа)", proto)
		}
		sni := l.get("sni", "peer")
		if sni == "" {
			return nil, nil, i18n.E("%s: reality without sni", "%s: reality без sni", proto)
		}
		pbk, sid, err := realityKeys(l)
		if err != nil {
			return nil, nil, err
		}
		if fp == "" {
			fp = "chrome" // sing-box requires uTLS for reality
		}
		if l.get("spx") != "" {
			warns = append(warns, i18n.T("spx (spiderX) is not used by sing-box", "spx (spiderX) не используется sing-box"))
		}
		return &TLS{Enabled: true, ServerName: sni, ALPN: alpn,
			UTLS:    &UTLS{Enabled: true, Fingerprint: fp},
			Reality: &Reality{Enabled: true, PublicKey: pbk, ShortID: sid}}, warns, nil
	default:
		return nil, nil, i18n.E("%s: security=%s is not supported", "%s: security=%s не поддерживается", proto, sec)
	}
}

// v2rayTransport is the transport of V2Ray-style links (type=…).
func v2rayTransport(l *rawLink, proto string) (*Transport, error) {
	host, path := l.get("host"), l.get("path")
	if err := checkPath(proto, path); err != nil {
		return nil, err
	}
	switch typ := l.get("type"); typ {
	case "", "tcp", "raw":
		if ht := l.get("headerType"); ht != "" && ht != "none" {
			return nil, i18n.E("%s: tcp with headerType=%s is not supported by sing-box", "%s: tcp с headerType=%s не поддерживается sing-box", proto, ht)
		}
		return nil, nil
	case "ws":
		t := &Transport{Type: "ws", Path: path}
		if host != "" {
			t.Headers = map[string]string{"Host": host}
		}
		// "/path?ed=2048" means early data in Sec-WebSocket-Protocol
		if p, q, ok := strings.Cut(path, "?"); ok {
			if v, err := url.ParseQuery(q); err == nil && v.Get("ed") != "" {
				ed, err := strconv.Atoi(v.Get("ed"))
				if err != nil {
					return nil, i18n.E("%s: invalid ed in path: %q", "%s: неверный ed в path: %q", proto, path)
				}
				t.Path, t.MaxEarlyData, t.EarlyDataHeaderName = p, ed, "Sec-WebSocket-Protocol"
			}
		}
		return t, nil
	case "grpc":
		return &Transport{Type: "grpc", ServiceName: l.get("serviceName")}, nil
	case "httpupgrade":
		t := &Transport{Type: "httpupgrade", Path: path}
		if host != "" {
			t.Host = host
		}
		return t, nil
	case "http", "h2":
		t := &Transport{Type: "http", Path: path}
		if host != "" {
			t.Host = strings.Split(host, ",")
		}
		return t, nil
	default:
		return nil, i18n.E("%s: transport %s is not supported by sing-box", "%s: транспорт %s не поддерживается sing-box", proto, typ)
	}
}
