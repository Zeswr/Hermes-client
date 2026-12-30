package subscription

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"hermes/internal/i18n"
)

// WireGuard in sing-box is an endpoint (the "endpoints" section), not an
// outbound. A node of type "wireguard" carries the endpoint; the config
// generator puts it there. It comes from a .conf file ([Interface]/[Peer]),
// a wireguard:// (wg://) share link as v2rayN, NekoBox and Hiddify write
// them, or the endpoints of a sing-box JSON subscription. Only these fields
// are taken over: never "system" (a system interface), "listen_port" or
// dial options.

type wgEndpoint struct {
	Type       string   `json:"type"`
	Tag        string   `json:"tag"`
	MTU        int      `json:"mtu,omitempty"`
	Address    []string `json:"address"`
	PrivateKey string   `json:"private_key"`
	Peers      []wgPeer `json:"peers"`
}

type wgPeer struct {
	Address                     string   `json:"address"`
	Port                        int      `json:"port"`
	PublicKey                   string   `json:"public_key"`
	PreSharedKey                string   `json:"pre_shared_key,omitempty"`
	AllowedIPs                  []string `json:"allowed_ips"`
	PersistentKeepaliveInterval int      `json:"persistent_keepalive_interval,omitempty"`
	Reserved                    []int    `json:"reserved,omitempty"`
}

func wgKey(s string) bool {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	return err == nil && len(b) == 32
}

// check fills in defaults and rejects what sing-box would.
func (e *wgEndpoint) check() error {
	e.Type = "wireguard"
	if !wgKey(e.PrivateKey) {
		return errors.New(i18n.T("WireGuard: no valid private key", "WireGuard: нет корректного приватного ключа"))
	}
	var addrs []string
	for _, a := range e.Address {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if !strings.Contains(a, "/") { // a single address
			if ip, err := netip.ParseAddr(a); err == nil {
				a = netip.PrefixFrom(ip, ip.BitLen()).String()
			}
		}
		if _, err := netip.ParsePrefix(a); err != nil {
			return i18n.E("WireGuard: invalid address %q", "WireGuard: неверный адрес %q", a)
		}
		addrs = append(addrs, a)
	}
	if len(addrs) == 0 {
		return errors.New(i18n.T("WireGuard: no interface address", "WireGuard: нет адреса интерфейса"))
	}
	e.Address = addrs
	if len(e.Peers) == 0 {
		return errors.New(i18n.T("WireGuard: no peer", "WireGuard: нет пира (сервера)"))
	}
	for i := range e.Peers {
		p := &e.Peers[i]
		if p.Address == "" || p.Port < 1 || p.Port > 65535 {
			return errors.New(i18n.T("WireGuard: no server address", "WireGuard: нет адреса сервера"))
		}
		if !wgKey(p.PublicKey) {
			return errors.New(i18n.T("WireGuard: no valid server public key", "WireGuard: нет корректного публичного ключа сервера"))
		}
		if p.PreSharedKey != "" && !wgKey(p.PreSharedKey) {
			return errors.New(i18n.T("WireGuard: invalid preshared key", "WireGuard: неверный общий ключ"))
		}
		if n := len(p.Reserved); n != 0 && n != 3 {
			return errors.New(i18n.T("WireGuard: reserved must be 3 bytes", "WireGuard: reserved должен быть из 3 байт"))
		}
		if len(p.AllowedIPs) == 0 {
			p.AllowedIPs = []string{"0.0.0.0/0", "::/0"}
		}
	}
	if e.Tag == "" {
		e.Tag = "WireGuard " + e.Peers[0].Address
	}
	return nil
}

func (e *wgEndpoint) node(tags tagSet, warns []string) (Node, error) {
	e.Tag = tags.unique(e.Tag)
	raw, err := json.Marshal(e)
	return Node{Tag: e.Tag, Type: "wireguard", Outbound: raw, Warnings: warns}, err
}

func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// hostPort splits "host:port" and "[v6]:port".
func hostPort(s string) (string, int, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(s))
	if err != nil {
		return "", 0, i18n.E("WireGuard: invalid Endpoint %q", "WireGuard: неверный Endpoint %q", s)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		return "", 0, i18n.E("WireGuard: invalid port in %q", "WireGuard: неверный порт в %q", s)
	}
	return host, p, nil
}

// amneziaKeys are AmneziaWG's obfuscation settings; sing-box has none.
var amneziaKeys = map[string]bool{"jc": true, "jmin": true, "jmax": true, "s1": true, "s2": true,
	"s3": true, "s4": true, "h1": true, "h2": true, "h3": true, "h4": true, "i1": true, "i2": true,
	"i3": true, "i4": true, "i5": true}

// isWGConf: a WireGuard configuration file.
func isWGConf(text string) bool {
	return strings.Contains(strings.ToLower(text), "[interface]")
}

// parseWGConf reads a WireGuard .conf file.
func parseWGConf(text string) (*Result, error) {
	e := &wgEndpoint{}
	var warns []string
	section := ""
	amnezia := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.IndexAny(line, "#;"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.Trim(line, "[] "))
			if section == "peer" {
				e.Peers = append(e.Peers, wgPeer{})
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch section {
		case "interface":
			switch k {
			case "privatekey":
				e.PrivateKey = v
			case "address":
				e.Address = append(e.Address, splitList(v)...)
			case "mtu":
				e.MTU, _ = strconv.Atoi(v)
			default:
				if amneziaKeys[k] {
					amnezia = true
				}
			}
		case "peer":
			p := &e.Peers[len(e.Peers)-1]
			switch k {
			case "publickey":
				p.PublicKey = v
			case "presharedkey":
				p.PreSharedKey = v
			case "endpoint":
				host, port, err := hostPort(v)
				if err != nil {
					return nil, err
				}
				p.Address, p.Port = host, port
			case "allowedips":
				p.AllowedIPs = append(p.AllowedIPs, splitList(v)...)
			case "persistentkeepalive":
				p.PersistentKeepaliveInterval, _ = strconv.Atoi(v)
			}
		}
	}
	if amnezia {
		warns = append(warns, i18n.T("AmneziaWG settings are not supported and were dropped: a server that needs them won't connect",
			"параметры AmneziaWG не поддерживаются и убраны: сервер, которому они нужны, не подключится"))
	}
	if err := e.check(); err != nil {
		return nil, err
	}
	n, err := e.node(newTagSet(), warns)
	if err != nil {
		return nil, err
	}
	return &Result{Kind: KindLinks, Nodes: []Node{n}}, nil
}

// parseWireGuardLink reads wireguard://PRIVATE_KEY@host:port?publickey=…
// &address=10.0.0.2/32,fd00::2/128&mtu=1280&reserved=1,2,3#name.
// Clients name the parameters differently; the common spellings are read.
func parseWireGuardLink(l *rawLink) (*wgEndpoint, error) {
	port, err := strconv.Atoi(l.port)
	if err != nil {
		return nil, i18n.E("WireGuard: invalid port %q", "WireGuard: неверный порт %q", l.port)
	}
	// keys are base64: a "+" turned into a space on the way is put back
	key := func(s string) string { return strings.ReplaceAll(s, " ", "+") }
	e := &wgEndpoint{
		Tag:        l.tag(),
		PrivateKey: key(l.user),
		Address:    splitList(getFold(l, "address", "ip", "localaddress", "local_address")),
		Peers: []wgPeer{{
			Address:      l.host,
			Port:         port,
			PublicKey:    key(getFold(l, "publickey", "public_key", "peer_public_key", "pbk")),
			PreSharedKey: key(getFold(l, "presharedkey", "pre_shared_key", "psk")),
			AllowedIPs:   splitList(getFold(l, "allowedips", "allowed_ips")),
		}},
	}
	if pk := getFold(l, "privatekey", "private_key", "secretkey"); pk != "" {
		e.PrivateKey = key(pk)
	}
	e.MTU, _ = strconv.Atoi(getFold(l, "mtu"))
	if ka, err := strconv.Atoi(getFold(l, "keepalive", "persistentkeepalive")); err == nil {
		e.Peers[0].PersistentKeepaliveInterval = ka
	}
	if r := getFold(l, "reserved"); r != "" {
		if e.Peers[0].Reserved = reservedBytes(r); e.Peers[0].Reserved == nil {
			return nil, i18n.E("WireGuard: invalid reserved %q", "WireGuard: неверный reserved %q", truncate(r))
		}
	}
	return e, e.check()
}

// reservedBytes reads "1,2,3" or its base64 form ("AQID", as sing-box and
// WARP tools write it); nil when it is neither.
func reservedBytes(s string) []int {
	var out []int
	if b, err := decodeBase64([]byte(s)); err == nil && len(b) == 3 && !strings.Contains(s, ",") {
		for _, v := range b {
			out = append(out, int(v))
		}
		return out
	}
	for _, v := range splitList(strings.Trim(s, "[]")) {
		b, err := strconv.Atoi(v)
		if err != nil || b < 0 || b > 255 {
			return nil
		}
		out = append(out, b)
	}
	return out
}

// getFold reads a link parameter whatever its letter case (publicKey,
// publickey…).
func getFold(l *rawLink, keys ...string) string {
	for _, k := range keys {
		for name, vals := range l.query {
			if strings.EqualFold(name, k) && len(vals) > 0 && vals[0] != "" {
				return vals[0]
			}
		}
	}
	return ""
}

// wgFromJSON takes a sing-box WireGuard endpoint, only its safe fields.
// "address" and "allowed_ips" may be a string or a list there.
func wgFromJSON(raw json.RawMessage) (*wgEndpoint, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	listable(m, "address")
	if peers, ok := m["peers"].([]any); ok {
		for _, p := range peers {
			if pm, ok := p.(map[string]any); ok {
				listable(pm, "allowed_ips")
				if s, ok := pm["reserved"].(string); ok {
					pm["reserved"] = reservedBytes(s)
				}
			}
		}
	}
	norm, _ := json.Marshal(m)
	e := &wgEndpoint{}
	if err := json.Unmarshal(norm, e); err != nil {
		return nil, err
	}
	return e, e.check()
}

func listable(m map[string]any, key string) {
	if s, ok := m[key].(string); ok {
		m[key] = []string{s}
	}
}
