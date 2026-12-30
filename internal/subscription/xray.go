package subscription

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"hermes/internal/i18n"
)

// Every vless:// server also gets an Xray outbound ("xray"): sing-box runs it
// unless the user picked Xray for VLESS, or sing-box can't (XHTTP, VLESS
// Encryption, TCP with an HTTP header): then "xray_only" is set and the
// sing-box fields are only for display. The config builder (config.SplitXray)
// turns a server Xray runs into a socks outbound to a local Xray.

// IsXray tells whether only Xray can run an outbound. Servers saved before
// "xray_only" existed got "xray" only when they needed it.
func IsXray(outbound json.RawMessage) bool {
	var o struct {
		Xray     json.RawMessage `json:"xray"`
		XrayOnly *bool           `json:"xray_only"`
	}
	if json.Unmarshal(outbound, &o) != nil || len(o.Xray) == 0 {
		return false
	}
	return o.XrayOnly == nil || *o.XrayOnly
}

// HasXray tells whether Xray can run an outbound.
func HasXray(outbound json.RawMessage) bool {
	var o struct {
		Xray json.RawMessage `json:"xray"`
	}
	return json.Unmarshal(outbound, &o) == nil && len(o.Xray) > 0
}

// Label is a server's protocol with its transport, security and flow for
// the list: "vless+reality+xtls", "vless+ws", "vless+xhttp+enc", "hy2",
// "hy2+obfs", "trojan+ws", "ss".
func Label(n Node) string {
	if n.Type == "hysteria2" {
		var o struct {
			Obfs *struct {
				Type string `json:"type"`
			} `json:"obfs"`
		}
		if json.Unmarshal(n.Outbound, &o) == nil && o.Obfs != nil && o.Obfs.Type != "" {
			return "hy2+obfs" // Salamander or Gecko
		}
		return "hy2"
	}
	switch n.Type {
	case "shadowsocks":
		return "ss"
	case "vless", "trojan", "vmess": // transport, Reality, flow as below
	default:
		return n.Type
	}
	var o struct {
		Flow      string `json:"flow"`
		Transport *struct {
			Type string `json:"type"`
		} `json:"transport"`
		TLS *struct {
			Enabled bool `json:"enabled"`
			Reality *struct {
				Enabled bool `json:"enabled"`
			} `json:"reality"`
		} `json:"tls"`
		Xray *struct {
			Settings struct {
				Encryption string `json:"encryption"`
				Flow       string `json:"flow"`
				// servers saved by 1.1.0 and earlier
				Vnext []struct {
					Users []struct {
						Encryption string `json:"encryption"`
						Flow       string `json:"flow"`
					} `json:"users"`
				} `json:"vnext"`
			} `json:"settings"`
			Stream struct {
				Network  string `json:"network"`
				Security string `json:"security"`
			} `json:"streamSettings"`
		} `json:"xray"`
	}
	if json.Unmarshal(n.Outbound, &o) != nil {
		return n.Type
	}
	network, security, flow, enc := "tcp", "", o.Flow, false
	switch {
	case o.Transport != nil:
		network = o.Transport.Type
	case o.Xray != nil && o.Xray.Stream.Network != "":
		network = o.Xray.Stream.Network
	}
	switch network {
	case "raw":
		network = "tcp"
	case "splithttp":
		network = "xhttp"
	}
	if o.TLS != nil && o.TLS.Enabled {
		security = "tls"
		if o.TLS.Reality != nil && o.TLS.Reality.Enabled {
			security = "reality"
		}
	}
	if o.Xray != nil {
		if sec := o.Xray.Stream.Security; security == "" && sec != "" && sec != "none" {
			security = sec
		}
		if e := o.Xray.Settings.Encryption; e != "" && e != "none" {
			enc = true
		}
		if flow == "" {
			flow = o.Xray.Settings.Flow
		}
		for _, v := range o.Xray.Settings.Vnext {
			for _, u := range v.Users {
				enc = enc || (u.Encryption != "" && u.Encryption != "none")
				if flow == "" {
					flow = u.Flow
				}
			}
		}
	}
	label := n.Type
	if network != "tcp" { // TCP is the default: not shown
		label += "+" + network
	}
	if security == "reality" { // TLS is nearly everywhere: only Reality is shown
		label += "+reality"
	}
	if strings.HasPrefix(flow, "xtls-rprx-vision") {
		label += "+xtls"
	}
	if enc {
		label += "+enc"
	}
	return label
}

// xrayVLESS builds the Xray outbound of a vless:// link. enc is the VLESS
// Encryption key, already checked ("" for none).
func xrayVLESS(l *rawLink, server string, port int, uuid, flow, enc string) (json.RawMessage, []string, error) {
	// flat: Xray 26.12.22 refuses the nested "vnext"
	if len(uuid) > 30 && !isUUID(uuid) { // Xray makes a UUID of a shorter text
		return nil, nil, i18n.E("vless: invalid uuid %q", "vless: неверный uuid %q", truncate(uuid))
	}
	settings := map[string]any{"address": server, "port": port, "id": uuid, "encryption": "none"}
	if enc != "" {
		settings["encryption"] = enc
	}
	switch flow {
	case "":
	case "xtls-rprx-vision", "xtls-rprx-vision-udp443":
		settings["flow"] = flow
	default:
		return nil, nil, i18n.E("vless: flow %q is not supported", "vless: flow %q не поддерживается", flow)
	}

	stream := map[string]any{}
	fp, warns := fingerprint(l)
	switch raw := strings.ToLower(l.get("fp")); {
	case raw == "randomizednoalpn", raw == "unsafe" && l.get("security") == "tls": // Xray's own
		fp, warns = raw, nil
	}
	fp = cmpOr(fp, "chrome")
	var alpn []string
	if a := l.get("alpn"); a != "" {
		alpn = strings.Split(a, ",")
	}
	switch sec := l.get("security"); sec {
	case "", "none":
		stream["security"] = "none"
	case "tls":
		tls := map[string]any{"serverName": cmpOr(l.tlsName(), server), "fingerprint": fp}
		if len(alpn) > 0 {
			tls["alpn"] = alpn
		}
		// Xray dropped allowInsecure (it refuses to start with it): a
		// self-signed server is trusted by its certificate's SHA-256 (pcs)
		// or by a name the certificate has (vcn)
		pcs, err := certPins(l.get("pcs", "pinnedPeerCertSha256"))
		if err != nil {
			return nil, nil, err
		}
		if pcs != "" {
			tls["pinnedPeerCertSha256"] = pcs
		}
		if vcn := l.get("vcn", "verifyPeerCertByName"); vcn != "" {
			tls["verifyPeerCertByName"] = vcn
		}
		if pcs == "" && isTrue(l.get("allowInsecure", "insecure")) {
			warns = append(warns, i18n.T("Xray no longer skips the certificate check (allowInsecure): a self-signed server needs pcs (its certificate's SHA-256) in the link",
				"Xray больше не отключает проверку сертификата (allowInsecure): самоподписанному серверу нужен pcs (SHA-256 сертификата) в ссылке"))
		}
		ech, err := echConfig(l)
		if err != nil {
			return nil, nil, err
		}
		if ech != "" {
			tls["echConfigList"] = ech
		}
		stream["security"], stream["tlsSettings"] = "tls", tls
	case "reality":
		if l.get("pbk") == "" {
			return nil, nil, errors.New(i18n.T("vless: reality without pbk (public key)", "vless: reality без pbk (публичного ключа)"))
		}
		if l.get("sni", "peer") == "" {
			return nil, nil, errors.New(i18n.T("vless: reality without sni", "vless: reality без sni"))
		}
		switch typ := l.get("type"); typ {
		case "ws", "httpupgrade":
			return nil, nil, i18n.E("vless: reality doesn't work with transport %s", "vless: reality не работает с транспортом %s", typ)
		}
		pbk, sid, err := realityKeys(l)
		if err != nil {
			return nil, nil, err
		}
		spx := l.get("spx")
		if spx != "" && spx[0] != '/' {
			spx = "/" + spx
		}
		if _, err := url.Parse(spx); err != nil {
			spx = "" // Xray panics on it
		}
		reality := map[string]any{"serverName": l.get("sni", "peer"),
			"fingerprint": fp, "publicKey": pbk, "shortId": sid, "spiderX": spx}
		if pqv := strings.TrimRight(l.get("pqv"), "="); pqv != "" { // the server's ML-DSA-65 key
			if b, err := base64.RawURLEncoding.DecodeString(pqv); err != nil || len(b) != 1952 {
				return nil, nil, i18n.E("reality: invalid pqv (ML-DSA-65 key) %q", "reality: неверный pqv (ключ ML-DSA-65) %q", truncate(pqv))
			}
			reality["mldsa65Verify"] = pqv
		}
		stream["security"], stream["realitySettings"] = "reality", reality
	default:
		return nil, nil, i18n.E("vless: security=%s is not supported", "vless: security=%s не поддерживается", l.get("security"))
	}

	host, path := l.get("host"), l.get("path")
	switch typ := l.get("type"); typ {
	case "", "tcp", "raw":
		stream["network"] = "raw"
		if l.get("headerType") == "http" {
			req := map[string]any{"path": []string{cmpOr(path, "/")}}
			if host != "" {
				req["headers"] = map[string]any{"Host": strings.Split(host, ",")}
			}
			stream["rawSettings"] = map[string]any{"header": map[string]any{"type": "http", "request": req}}
		}
	case "ws":
		ws := map[string]any{"path": cmpOr(path, "/")}
		if host != "" {
			ws["host"] = host
		}
		stream["network"], stream["wsSettings"] = "ws", ws
	case "grpc":
		g := map[string]any{"serviceName": l.get("serviceName")}
		if l.get("mode") == "multi" {
			g["multiMode"] = true
		}
		if a := l.get("authority"); a != "" {
			g["authority"] = a
		}
		stream["network"], stream["grpcSettings"] = "grpc", g
	case "httpupgrade":
		h := map[string]any{"path": cmpOr(path, "/")}
		if host != "" {
			h["host"] = host
		}
		stream["network"], stream["httpupgradeSettings"] = "httpupgrade", h
	case "xhttp", "splithttp":
		mode := cmpOr(l.get("mode"), "auto")
		switch mode {
		case "auto", "packet-up", "stream-up", "stream-one":
		default:
			return nil, nil, i18n.E("vless: unknown XHTTP mode %q", "vless: неизвестный режим XHTTP %q", mode)
		}
		x := map[string]any{"path": cmpOr(path, "/"), "mode": mode}
		if host != "" {
			x["host"] = host
		}
		if e := l.get("extra"); e != "" {
			var extra map[string]any
			if err := json.Unmarshal([]byte(e), &extra); err != nil {
				return nil, nil, i18n.E("vless: invalid extra (XHTTP settings): %w", "vless: неверный extra (настройки XHTTP): %w", err)
			}
			if cut := xraySafe(extra); len(cut) > 0 {
				warns = append(warns, i18n.F("removed from extra (local files): %s", "из extra удалено (локальные файлы): %s", strings.Join(cut, ", ")))
			}
			// refused by Xray at start: Host among the headers (it is
			// "host"), allowInsecure of the download server
			headers, _ := extra["headers"].(map[string]any)
			for k, v := range headers {
				if strings.EqualFold(k, "host") {
					delete(headers, k)
					if h, _ := v.(string); h != "" && host == "" {
						x["host"] = h
					}
				}
			}
			if d, _ := extra["downloadSettings"].(map[string]any); d != nil {
				if _, on := DropInsecure(d); on {
					warns = append(warns, i18n.T("Xray no longer skips the certificate check (allowInsecure) of the download server",
						"Xray больше не отключает проверку сертификата (allowInsecure) у сервера загрузки"))
				}
			}
			x["extra"] = extra
		}
		stream["network"], stream["xhttpSettings"] = "xhttp", x
	default:
		return nil, nil, i18n.E("vless: transport %s is not supported", "vless: транспорт %s не поддерживается", typ)
	}

	mask, err := finalMask(l.get("fm"))
	if err != nil {
		return nil, nil, err
	}
	if mask != nil {
		stream["finalmask"] = mask
	}

	raw, err := json.Marshal(map[string]any{
		"protocol":       "vless",
		"settings":       settings,
		"streamSettings": stream,
	})
	return raw, warns, err
}

// checkVLESSEncryption checks a client "encryption" of VLESS Encryption:
// mlkem768x25519plus.<native|xorpub|random>.<0rtt|1rtt>[.<padding>…].<key>[.<key>…],
// each key an X25519 (32 bytes) or ML-KEM-768 (1184 bytes) public key in
// unpadded base64url. A broken key makes Xray 26.3.27 panic, which on
// Android takes the whole app down.
func checkVLESSEncryption(enc string) error {
	bad := func() error {
		return i18n.E("vless: invalid encryption (VLESS Encryption key): %q",
			"vless: неверный encryption (ключ VLESS Encryption): %q", truncate(enc))
	}
	parts := strings.Split(enc, ".")
	if len(parts) < 4 || parts[0] != "mlkem768x25519plus" {
		return bad()
	}
	switch parts[1] {
	case "native", "xorpub", "random":
	default:
		return bad()
	}
	if parts[2] != "0rtt" && parts[2] != "1rtt" {
		return bad()
	}
	keys := parts[3:]
	for len(keys) > 0 && len(keys[0]) < 20 { // as Xray tells padding from keys
		keys = keys[1:]
	}
	if len(keys) == 0 || !vlessPadding(parts[3:len(parts)-len(keys)]) {
		return bad()
	}
	for _, k := range keys {
		b, err := base64.RawURLEncoding.DecodeString(k)
		if err != nil || (len(b) != 32 && len(b) != 1184) {
			return bad()
		}
	}
	return nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// xraySafe cuts what a link must not make Xray do on this computer: read or
// write files (certificates, key logs), or send traffic elsewhere through
// another outbound. Returns the removed keys.
func xraySafe(v any) []string {
	var cut []string
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				lk := strings.ToLower(k)
				if strings.Contains(lk, "file") || lk == "certificates" || lk == "masterkeylog" ||
					lk == "dialerproxy" || lk == "interface" {
					delete(x, k)
					cut = append(cut, prefix+k)
					continue
				}
				walk(prefix+k+".", val)
			}
		case []any:
			for _, val := range x {
				walk(prefix, val)
			}
		}
	}
	walk("", v)
	return cut
}

// certPins checks pcs, certificate SHA-256 hashes (hex, colons allowed)
// separated by commas, as Xray takes them.
func certPins(pcs string) (string, error) {
	for v := range strings.SplitSeq(pcs, ",") {
		v = strings.ReplaceAll(strings.TrimSpace(v), ":", "")
		if b, err := hex.DecodeString(v); v != "" && (err != nil || len(b) != 32) {
			return "", i18n.E("invalid pcs (certificate SHA-256): %q", "неверный pcs (SHA-256 сертификата): %q", truncate(v))
		}
	}
	return strings.TrimSpace(pcs), nil
}

// xrayHysteria2 is the Xray outbound of a Hysteria2 server (o, from its
// link) whose certificate is pinned by its SHA-256 (pcs): obfuscation and
// port hopping become Xray's finalmask.
func xrayHysteria2(o *Outbound, pcs string) (json.RawMessage, error) {
	tls := map[string]any{"alpn": []string{"h3"}, "pinnedPeerCertSha256": pcs}
	if o.TLS != nil && o.TLS.ServerName != "" {
		tls["serverName"] = o.TLS.ServerName
	}
	stream := map[string]any{"network": "hysteria", "security": "tls", "tlsSettings": tls,
		"hysteriaSettings": map[string]any{"version": 2, "auth": o.Password}}
	var udp []any
	if ob := o.Obfs; ob != nil {
		if len(ob.Password) < 4 {
			return nil, errors.New(i18n.T("hysteria2: with pinSHA256 the obfs-password must be at least 4 characters (Xray runs the server)",
				"hysteria2: с pinSHA256 obfs-password должен быть не короче 4 символов (сервер запускает Xray)"))
		}
		s := map[string]any{"password": ob.Password}
		if ob.Type == "gecko" {
			// without a size Xray runs plain Salamander; sing-box's defaults
			lo, hi := ob.MinPacketSize, ob.MaxPacketSize
			if hi == 0 {
				lo, hi = 512, 1200
			}
			s["packetSize"] = fmt.Sprintf("%d-%d", lo, hi)
		}
		udp = append(udp, map[string]any{"type": "salamander", "settings": s})
	}
	if len(o.ServerPorts) > 0 {
		var ports []string
		for _, r := range o.ServerPorts {
			ports = append(ports, strings.Replace(r, ":", "-", 1))
		}
		udp = append(udp, map[string]any{"type": "udphop", "settings": map[string]any{
			"mode": "intervalRemote", "remotePorts": strings.Join(ports, ",")}})
	}
	if len(udp) > 0 {
		stream["finalmask"] = map[string]any{"udp": udp}
	}
	return json.Marshal(map[string]any{"protocol": "hysteria",
		"settings":       map[string]any{"version": 2, "address": o.Server, "port": o.ServerPort},
		"streamSettings": stream})
}
