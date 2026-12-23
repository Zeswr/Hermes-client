package config

import (
	"encoding/json"
	"fmt"
	"net"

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
	Servers   []XrayServer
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
// nested settings.vnext of VLESS (since 26.12.22), now flat settings.
func upToDate(raw json.RawMessage) json.RawMessage {
	var o map[string]any
	if json.Unmarshal(raw, &o) != nil {
		return raw
	}
	changed := false
	stream, _ := o["streamSettings"].(map[string]any)
	tls, _ := stream["tlsSettings"].(map[string]any)
	if _, ok := tls["allowInsecure"]; ok {
		delete(tls, "allowInsecure")
		changed = true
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
		}
		outbounds = append(outbounds, o)
		rules = append(rules, M{"inboundTag": []string{in}, "outboundTag": out})
	}
	log := M{"loglevel": or(x.LogLevel, "warning")}
	if x.LogFile != "" {
		log["error"] = x.LogFile
	}
	return json.MarshalIndent(M{
		"log":       log,
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing":   M{"rules": rules},
	}, "", "  ")
}

// hosts are the server domains Xray resolves: through the local DNS, as
// sing-box resolves its own servers (the remote DNS may need Xray itself).
func (x *Xray) hosts() []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range x.Servers {
		if net.ParseIP(s.Host) == nil && s.Host != "" && !seen[s.Host] {
			seen[s.Host] = true
			out = append(out, s.Host)
		}
	}
	return out
}
