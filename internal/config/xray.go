package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"hermes/internal/subscription"
)

// Servers sing-box can't dial (XHTTP) go through Xray: each becomes a socks
// outbound to its own port of a local Xray, which carries the traffic to the
// server. Routing, the kill switch, ping and "auto" stay sing-box's. Xray's
// own connections enter the TUN like any app's and go out direct by a rule.

// XraySocksUser is the user of Xray's local socks inbounds.
const XraySocksUser = "hermes"

// XrayServer is one server Xray runs.
type XrayServer struct {
	Tag      string          // the sing-box outbound that leads to it
	Port     int             // its socks port on 127.0.0.1
	Host     string          // the server's address, resolved locally
	Outbound json.RawMessage // the Xray outbound
	// Via: in a chain, the sing-box outbound Xray reaches the server
	// through (the server before it), by the core's chain inbound
	Via string
	// Broken: why Xray refused it (Refuse). Unresolved: its address is not
	// known now (Android). Both are left out of Xray's config.
	Broken     string
	Unresolved bool
}

// ChainInbound is the core's socks inbound Xray reaches the servers before
// its own through; each user (XrayViaUser) goes out by one outbound.
const ChainInbound = "chain-in"

// XrayViaUser is the chain inbound user of server i.
func XrayViaUser(i int) string { return fmt.Sprintf("via%d", i) }

// Xray is what the local Xray runs; nil when no server needs it.
type Xray struct {
	Exe      string // xray.exe: its traffic goes direct
	Password string // of the socks inbounds (and of the chain inbound)
	ViaPort  int    // the core's chain inbound; 0: no server goes through one
	LogLevel string // Xray's: "" = warning
	LogFile  string // where Xray writes its log; "" = its output
	// Interface: the network adapter Xray's sockets are bound to, outside
	// the TUN (Windows); "" = wherever the routes lead
	Interface string
	// Hosts: addresses of the DNS servers asked for ECH configs, where the
	// system resolver can't be used (Android)
	Hosts   map[string]string
	Servers []XrayServer
}

func (s XrayServer) runs() bool { return s.Broken == "" && !s.Unresolved }

var refusedOut = regexp.MustCompile(`with tag out-(\d+)\b(?: > )?(.*)`)

// Refuse finds the server an error of Xray's start is about and marks it
// broken: the others can start without it. nil if it is about none, or none
// would be left.
func (x *Xray) Refuse(err error) *XrayServer {
	m := refusedOut.FindStringSubmatch(err.Error())
	if m == nil {
		return nil
	}
	i, _ := strconv.Atoi(m[1])
	if i >= len(x.Servers) || x.Servers[i].Broken != "" {
		return nil
	}
	s := &x.Servers[i]
	s.Broken = strings.ReplaceAll(strings.TrimSpace(m[2]), "infra/conf: ", "")
	if s.Broken == "" {
		s.Broken = "Xray"
	}
	return s
}

// OneOnly: two Xrays in one process (Android) would get in each other's way:
// the dialer to a chain's server before and the DNS client are the process's.
func (x *Xray) OneOnly() bool {
	return slices.ContainsFunc(x.Servers, func(s XrayServer) bool {
		var o map[string]any
		_ = json.Unmarshal(s.Outbound, &o)
		stream, _ := o["streamSettings"].(map[string]any)
		return s.Via != "" || subscription.ECHServer(stream) != "" || subscription.ECHServer(subscription.DownloadSettings(o)) != ""
	})
}

// Works: some server is not broken.
func (x *Xray) Works() bool {
	return slices.ContainsFunc(x.Servers, XrayServer.runs)
}

// BrokenServer is the error for a picked server Xray refused; nil if it
// did not.
func (x *Xray) BrokenServer(tag string) error {
	for _, s := range x.Servers {
		if s.Tag == tag && s.Broken != "" {
			return &RefusedError{tag, s.Broken}
		}
	}
	return nil
}

// echSockopt: the question for the ECH config goes the way of the server
// itself (by the chain, past the TUN).
func (x *Xray) echSockopt(o map[string]any) {
	streams := []map[string]any{subscription.DownloadSettings(o)}
	main, _ := o["streamSettings"].(map[string]any)
	sockopt, _ := main["sockopt"].(map[string]any)
	for _, stream := range append(streams, main) {
		if subscription.ECHServer(stream) == "" {
			continue
		}
		opt := M{}
		for _, k := range []string{"dialerProxy", "interface"} {
			if v, ok := sockopt[k]; ok {
				opt[k] = v
			}
		}
		if len(x.Hosts) > 0 && opt["dialerProxy"] == nil {
			opt["domainStrategy"] = "UseIPv4"
		}
		stream["tlsSettings"].(map[string]any)["echSockopt"] = opt
	}
}

// SplitXray swaps the servers Xray runs for socks outbounds to it: those
// only Xray can run, and with preferXray (the user's choice of core for
// VLESS) every one Xray can, except one after the first in a chain (sing-box
// runs those). A server Xray runs further along a chain reaches its server
// through the one before it (Via). port returns a free local port for each.
// The rest lose their Xray part, which sing-box would reject. x is nil when
// Xray isn't needed.
func SplitXray(nodes []subscription.Node, exe, password string, preferXray bool, port func() (int, error)) ([]subscription.Node, *Xray, error) {
	var x *Xray
	out := make([]subscription.Node, len(nodes))
	for i, n := range nodes {
		out[i] = n
		var o map[string]json.RawMessage
		if json.Unmarshal(n.Outbound, &o) != nil || len(o["xray"]) == 0 {
			continue
		}
		_, chained := o["detour"]
		if !subscription.IsXray(n.Outbound) && !(preferXray && !chained) {
			delete(o, "xray")
			delete(o, "xray_only")
			raw, err := json.Marshal(o)
			if err != nil {
				return nil, nil, err
			}
			out[i].Outbound = raw
			continue
		}
		var server, via string
		_ = json.Unmarshal(o["server"], &server)
		_ = json.Unmarshal(o["detour"], &via)
		if x == nil {
			x = &Xray{Exe: exe, Password: password}
		}
		p, err := port()
		if err != nil {
			return nil, nil, err
		}
		socks, err := json.Marshal(M{"type": "socks", "tag": n.Tag, "server": "127.0.0.1", "server_port": p,
			"version": "5", "username": XraySocksUser, "password": password})
		if err != nil {
			return nil, nil, err
		}
		out[i].Outbound = socks
		x.Servers = append(x.Servers, XrayServer{Tag: n.Tag, Port: p, Host: server, Outbound: upToDate(o["xray"]), Via: via})
		if via != "" && x.ViaPort == 0 {
			if x.ViaPort, err = port(); err != nil {
				return nil, nil, err
			}
		}
	}
	return out, x, nil
}

// upToDate rewrites what servers saved by earlier versions carry and Xray no
// longer starts with: tlsSettings.allowInsecure (refused since 26.2) and the
// nested settings.vnext of VLESS (since 26.12.22), now flat settings. The
// empty packet size 1.1.1 saved for Gecko, and h2 offered for WebSocket and
// HTTPUpgrade (onlyHTTP1).
func upToDate(raw json.RawMessage) json.RawMessage {
	var o map[string]any
	if json.Unmarshal(raw, &o) != nil {
		return raw
	}
	changed := false
	stream, _ := o["streamSettings"].(map[string]any)
	tls, _ := stream["tlsSettings"].(map[string]any)
	if dropped, _ := subscription.DropInsecure(stream); dropped {
		changed = true
	}
	if d := subscription.DownloadSettings(o); d != nil {
		if dropped, _ := subscription.DropInsecure(d); dropped {
			changed = true
		}
	}
	if n, _ := stream["network"].(string); (n == "ws" || n == "httpupgrade") && len(tls) > 0 && offersH2(tls["alpn"]) {
		tls["alpn"] = []string{"http/1.1"}
		changed = true
	}
	mask, _ := stream["finalmask"].(map[string]any)
	udp, _ := mask["udp"].([]any)
	for _, u := range udp {
		m, _ := u.(map[string]any)
		if s, _ := m["settings"].(map[string]any); s["packetSize"] == "0-0" {
			s["packetSize"] = "512-1200"
			changed = true
		}
	}
	settings, _ := o["settings"].(map[string]any)
	if vnext, _ := settings["vnext"].([]any); len(vnext) == 1 {
		server, _ := vnext[0].(map[string]any)
		users, _ := server["users"].([]any)
		if len(users) == 1 {
			flat := map[string]any{"address": server["address"], "port": server["port"]}
			user, _ := users[0].(map[string]any)
			for k, v := range user {
				flat[k] = v
			}
			o["settings"] = flat
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(o)
	if err != nil {
		return raw
	}
	return out
}

// offersH2: the ALPN list (of JSON) has something besides http/1.1.
func offersH2(alpn any) bool {
	list, ok := alpn.([]any)
	if !ok {
		list = []any{alpn}
	}
	for _, p := range list {
		if s, _ := p.(string); s != "" && s != "http/1.1" {
			return true
		}
	}
	return false
}

// onlyHTTP1 leaves only http/1.1 in the ALPN of WebSocket and HTTPUpgrade:
// they are HTTP/1.1, but panels write alpn=h2,http/1.1 into the links, and a
// server that knows h2 (nginx, a CDN) picks it: neither core connects then.
func onlyHTTP1(o M) {
	t, _ := o["transport"].(M)
	tls, _ := o["tls"].(M)
	if typ, _ := t["type"].(string); (typ == "ws" || typ == "httpupgrade") && len(tls) > 0 && offersH2(tls["alpn"]) {
		tls["alpn"] = []string{"http/1.1"}
	}
}

// withoutXray drops the Xray part of servers sing-box runs (SplitXray does
// it already; this keeps Build safe on its own): sing-box rejects it.
func withoutXray(nodes []subscription.Node) ([]subscription.Node, error) {
	out := nodes
	for i, n := range nodes {
		if !subscription.HasXray(n.Outbound) {
			continue
		}
		var o map[string]json.RawMessage
		if err := json.Unmarshal(n.Outbound, &o); err != nil {
			return nil, err
		}
		delete(o, "xray")
		delete(o, "xray_only")
		raw, err := json.Marshal(o)
		if err != nil {
			return nil, err
		}
		if &out[0] == &nodes[0] {
			out = append([]subscription.Node(nil), nodes...)
		}
		out[i].Outbound = raw
	}
	return out, nil
}

// Config is Xray's config: per server a socks inbound on 127.0.0.1 with a
// password, routed to that server's outbound.
func (x *Xray) Config() ([]byte, error) {
	var inbounds, outbounds, rules []any
	for i, s := range x.Servers {
		if !s.runs() {
			continue // the others keep their numbers: the core knows them (XrayViaUser)
		}
		in, out := fmt.Sprintf("in-%d", i), fmt.Sprintf("out-%d", i)
		inbounds = append(inbounds, M{"tag": in, "listen": "127.0.0.1", "port": s.Port, "protocol": "socks",
			"settings": M{"auth": "password", "udp": true,
				"accounts": []any{M{"user": XraySocksUser, "pass": x.Password}}}})
		var o map[string]any
		if err := json.Unmarshal(s.Outbound, &o); err != nil {
			return nil, err
		}
		o["tag"] = out
		if s.Via != "" {
			// to its server through the core's chain inbound, which sends
			// this user out by the server before it in the chain
			via := fmt.Sprintf("via-%d", i)
			outbounds = append(outbounds, M{"tag": via, "protocol": "socks", "settings": M{
				"address": "127.0.0.1", "port": x.ViaPort, "user": XrayViaUser(i), "pass": x.Password}})
			stream, _ := o["streamSettings"].(map[string]any)
			if stream == nil {
				stream = map[string]any{}
				o["streamSettings"] = stream
			}
			sockopt, _ := stream["sockopt"].(map[string]any)
			if sockopt == nil {
				sockopt = map[string]any{}
				stream["sockopt"] = sockopt
			}
			sockopt["dialerProxy"] = via
			sockopt["penetrate"] = true // XHTTP's separate download goes the same way
		} else if x.Interface != "" {
			stream, _ := o["streamSettings"].(map[string]any)
			if stream == nil {
				stream = map[string]any{}
				o["streamSettings"] = stream
			}
			sockopt, _ := stream["sockopt"].(map[string]any)
			if sockopt == nil {
				sockopt = map[string]any{}
				stream["sockopt"] = sockopt
			}
			sockopt["interface"] = x.Interface
			sockopt["penetrate"] = true
		}
		x.echSockopt(o)
		outbounds = append(outbounds, o)
		rules = append(rules, M{"inboundTag": []string{in}, "outboundTag": out})
	}
	log := M{"loglevel": or(x.LogLevel, "warning")}
	if x.LogFile != "" {
		log["error"] = x.LogFile
	}
	cfg := M{
		"log":       log,
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing":   M{"rules": rules},
	}
	if len(x.Hosts) > 0 {
		cfg["dns"] = M{"hosts": x.Hosts}
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// hosts are the server domains Xray resolves: through the local DNS, as
// sing-box resolves its own servers (the remote DNS may need Xray itself).
func (x *Xray) hosts() []string {
	var out []string
	seen := map[string]bool{}
	add := func(host string) {
		if net.ParseIP(host) == nil && host != "" && !seen[host] {
			seen[host] = true
			out = append(out, host)
		}
	}
	for _, s := range x.Servers {
		add(s.Host)
		var o map[string]any
		if json.Unmarshal(s.Outbound, &o) == nil { // XHTTP's download server
			d := subscription.DownloadSettings(o)
			host, _ := d["address"].(string)
			add(host)
			stream, _ := o["streamSettings"].(map[string]any)
			for _, st := range []map[string]any{stream, d} { // asked for the ECH config
				if u, err := url.Parse(subscription.ECHServer(st)); err == nil && s.Via == "" {
					add(u.Hostname())
				}
			}
		}
	}
	return out
}
