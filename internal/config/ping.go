package config

import (
	"encoding/json"

	"hermes/internal/subscription"
)

// Ping goes through the running core. Servers it doesn't have yet (added by
// a refresh) are measured by a second core without a TUN, started for the
// test only: the connection in use is not touched.

// ForPing are the settings of that core: its own local ports, its sockets
// bound to the adapter iface, outside the first core's TUN ("": wherever the
// routes lead), and nothing the test doesn't need.
func ForPing(s Settings, port func() (int, error), iface string) (Settings, error) {
	s.DisableTUN, s.Interface = true, iface
	s.Routing, s.AutoGroups, s.ServerOutbound, s.Selected = Routing{}, []AutoGroup{}, nil, ""
	s.LogOutput = ""
	for _, p := range []*int{&s.MixedPort, &s.PingPort, &s.ClashPort} {
		var err error
		if *p, err = port(); err != nil {
			return s, err
		}
	}
	return s, nil
}

// NodesFor are the nodes with the tags in want and those they go through (in
// a chain), in order.
func NodesFor(nodes []subscription.Node, want map[string]bool) []subscription.Node {
	need := make(map[string]bool, len(want))
	for t := range want {
		need[t] = true
	}
	for found := true; found; { // until no node brings another
		found = false
		for _, n := range nodes {
			if d := field(n.Outbound, "detour"); need[n.Tag] && d != "" && !need[d] {
				need[d], found = true, true
			}
		}
	}
	var out []subscription.Node
	for _, n := range nodes {
		if need[n.Tag] {
			out = append(out, n)
		}
	}
	return out
}

func field(raw []byte, name string) string {
	var o map[string]json.RawMessage
	_ = json.Unmarshal(raw, &o)
	var v string
	_ = json.Unmarshal(o[name], &v)
	return v
}

// ServerID is what a server is apart from its name: one only renamed by a
// refresh keeps it. "" for what is not an outbound.
func ServerID(outbound []byte) string {
	var o map[string]any
	if json.Unmarshal(outbound, &o) != nil {
		return ""
	}
	return signature(o)
}

// SameWireGuard: one of the nodes has a WireGuard key that a running server
// has. Two cores can't use one key at a time: the server answers the last
// one it heard, and the connection in use would break.
func SameWireGuard(nodes []subscription.Node, running map[string][]byte) bool {
	keys := map[string]bool{}
	for _, raw := range running {
		if k := field(raw, "private_key"); k != "" {
			keys[k] = true
		}
	}
	for _, n := range nodes {
		if keys[field(n.Outbound, "private_key")] {
			return true
		}
	}
	return false
}
