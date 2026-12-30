package app

import (
	"encoding/json"
	"hermes/internal/config"
	"strings"
	"testing"
)

// A chain is its exit server under the chain's name, sent through the
// entry server's tag in the same config; a chain whose server is gone is
// left out of the config and shown broken.
func chainOf(tags ...string) []NodeRef {
	var out []NodeRef
	for _, t := range tags {
		out = append(out, NodeRef{manualID, t})
	}
	return out
}

func TestChainsInConfig(t *testing.T) {
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "vless_grpc", "hy2_hopping")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Germany")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Germany")); err == nil {
		t.Fatal("the same chain twice")
	}
	if err := s.AddChain(chainOf("Germany", "Germany")); err == nil {
		t.Fatal("a chain of one server")
	}
	if err := s.AddChain(chainOf("Hop", "Germany")); err != nil {
		t.Fatal(err)
	}

	nodes, keys, _, err := s.p.configNodes()
	if err != nil {
		t.Fatal(err)
	}
	outbound := map[string]map[string]any{}
	for i, n := range nodes {
		var m map[string]any
		_ = json.Unmarshal(n.Outbound, &m)
		outbound[keys[i]] = m
	}
	chain := outbound[nodeKey(chainsID, "gRPC → Germany")]
	if chain == nil || chain["detour"] != "gRPC" || chain["type"] != "hysteria2" || chain["tag"] != "gRPC → Germany" {
		t.Fatalf("chain outbound %v", chain)
	}
	if _, ok := outbound[nodeKey(manualID, "Germany")]["detour"]; ok {
		t.Fatal("the exit server itself got a detour")
	}

	if view := s.Status().Subs; view[len(view)-1].Nodes[0].Type != "vless+grpc → hy2" {
		t.Fatalf("chain label %q", view[len(view)-1].Nodes[0].Type)
	}

	// picked like any server; the core's selector gets the chain
	if err := s.SelectNode(chainsID, "Hop → Germany"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	cfg, _, _, _, err := s.buildLocked()
	s.mu.Unlock()
	if err != nil || !strings.Contains(string(cfg), `"default": "Hop → Germany"`) {
		t.Fatalf("selector: %v\n%s", err, cfg)
	}

	// the entry server is deleted: the chain stays, broken, out of the config
	if err := s.DeleteNode(manualID, "Hop"); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	var view *SubView
	for i := range st.Subs {
		if st.Subs[i].ID == chainsID {
			view = &st.Subs[i]
		}
	}
	if view == nil || !view.Chain || len(view.Nodes) != 2 || view.Nodes[0].Broken || !view.Nodes[1].Broken {
		t.Fatalf("chains view %+v", view)
	}
	if st.SelectedSub == chainsID && st.Selected == "Hop → Germany" {
		t.Fatal("a broken chain stays picked")
	}
	nodes, _, _, _ = s.p.configNodes()
	for _, n := range nodes {
		if n.Tag == "Hop → Germany" {
			t.Fatal("a broken chain went into the config")
		}
	}

	if err := s.DeleteChain("Hop → Germany"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSubscription(chainsID); err != nil || len(s.p.Chains) != 0 {
		t.Fatalf("delete all: %v %v", err, s.p.Chains)
	}
}

// A WireGuard .conf has no server name: the file's name is used.
func TestWireGuardFileName(t *testing.T) {
	s := newService(t, t.TempDir())
	conf := "[Interface]\nPrivateKey = AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=\nAddress = 10.0.0.2/32\n" +
		"[Peer]\nPublicKey = AgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4fICE=\nEndpoint = 1.2.3.4:51820\n"
	if _, err := s.ImportFile(conf, "netherlands"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportFile(conf, "netherlands"); err != nil {
		t.Fatal(err)
	}
	m := s.p.sub(manualID)
	if m == nil || len(m.Result.Nodes) != 2 || m.Result.Nodes[0].Tag != "netherlands" || m.Result.Nodes[1].Tag != "netherlands 2" {
		t.Fatalf("%+v", m)
	}
}

// Three servers and more: each goes through the one before; the middle ones
// are in the config only. A chain saved as entry/exit still reads.
func TestLongChain(t *testing.T) {
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "vless_grpc", "hy2_hopping")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Hop", "Germany")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Hop", "gRPC")); err == nil {
		t.Fatal("a server twice in a chain")
	}
	nodes, keys, _, err := s.p.configNodes()
	if err != nil {
		t.Fatal(err)
	}
	byTag := map[string]map[string]any{}
	keyOf := map[string]string{}
	for i, n := range nodes {
		var m map[string]any
		_ = json.Unmarshal(n.Outbound, &m)
		byTag[n.Tag], keyOf[n.Tag] = m, keys[i]
	}
	const name = "gRPC → Hop → Germany"
	mid := byTag[name+" · 2"]
	if mid == nil || mid["detour"] != "gRPC" || keyOf[name+" · 2"] != nodeKey(chainHopsID, name+" · 2") {
		t.Fatalf("middle server %v", mid)
	}
	if last := byTag[name]; last == nil || last["detour"] != name+" · 2" || keyOf[name] != nodeKey(chainsID, name) {
		t.Fatalf("last server %v", last)
	}

	var old struct {
		Chains []Chain `json:"chains"`
	}
	if err := json.Unmarshal([]byte(`{"chains":[{"entry":{"sub":"manual","tag":"Hop"},"exit":{"sub":"manual","tag":"Germany"}}]}`), &old); err != nil {
		t.Fatal(err)
	}
	s.p.Chains = old.Chains
	if v := s.p.chainViews(); len(v) != 1 || v[0].Name != "Hop → Germany" || v[0].broken() {
		t.Fatalf("entry/exit chain %+v", v)
	}
}

// Editing replaces the servers; a picked chain stays picked under its new
// name, and the view lists each server for flags.
func TestEditChain(t *testing.T) {
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "vless_grpc", "hy2_hopping")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Germany")); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(chainsID, "gRPC → Germany"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditChain("gRPC → Germany", chainOf("gRPC", "Hop", "Germany")); err != nil {
		t.Fatal(err)
	}
	if s.p.SelectedNode != "gRPC → Hop → Germany" {
		t.Fatalf("selection %q", s.p.SelectedNode)
	}
	st := s.Status()
	n := st.Subs[len(st.Subs)-1].Nodes[0]
	if len(n.Hops) != 3 || n.Hops[1].Tag != "Hop" || n.Hops[1].Type != "hy2" {
		t.Fatalf("hops %+v", n.Hops)
	}
	if err := s.EditChain("nope", chainOf("gRPC", "Hop")); err == nil {
		t.Fatal("edited a missing chain")
	}
}

// An edited server keeps its place; a new name follows into the chains and
// the selection.
func TestEditNode(t *testing.T) {
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "vless_grpc")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Germany")); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(chainsID, "gRPC → Germany"); err != nil {
		t.Fatal(err)
	}
	rule := func(sub, tag string) config.RouteRule {
		return config.RouteRule{Name: tag, Enabled: true, Action: config.ActionServer, Network: "udp", Server: &config.ServerRef{Sub: sub, Tag: tag}}
	}
	id, err := s.SaveProfile(config.Profile{Name: "p", Rules: []config.RouteRule{rule(manualID, "gRPC"), rule(chainsID, "gRPC → Germany")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditNode(manualID, "gRPC", "socks5://1.2.3.4:1080#Germany"); err != nil {
		t.Fatal(err)
	}
	for _, p := range s.Status().Profiles { // rules follow the new names
		if p.ID == id && (p.Rules[0].Server.Tag != "Germany 2" || p.Rules[1].Server.Tag != "Germany 2 → Germany") {
			t.Fatalf("rules %+v %+v", p.Rules[0].Server, p.Rules[1].Server)
		}
	}
	st := s.Status()
	if st.Subs[0].Nodes[0].Tag != "Germany" || st.Subs[0].Nodes[1].Tag != "Germany 2" || st.Subs[0].Nodes[1].Type != "socks" {
		t.Fatalf("nodes %+v", st.Subs[0].Nodes)
	}
	if st.SelectedSub != chainsID || st.Selected != "Germany 2 → Germany" {
		t.Fatalf("selected %q %q", st.SelectedSub, st.Selected)
	}
	if _, err := s.EditNode(manualID, "Germany", "nope"); err == nil {
		t.Fatal("a bad link was taken")
	}
	if _, err := s.EditNode(manualID, "Germany", "socks5://a:1\nsocks5://b:1"); err == nil {
		t.Fatal("two links were taken")
	}
}

// Groups and servers stay in the order the user put them.
func TestOrder(t *testing.T) {
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "vless_grpc", "hy2_hopping")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("gRPC", "Germany")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain(chainOf("Hop", "Germany")); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(chainsID, "Hop → Germany"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGroupOrder([]string{chainsID, manualID}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNodeOrder(manualID, []string{"Hop", "Germany", "gRPC"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNodeOrder(chainsID, []string{"Hop → Germany", "gRPC → Germany"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNodeOrder(manualID, []string{"Hop", "Germany"}); err == nil {
		t.Fatal("a server left out was taken")
	}
	st := s.Status()
	if st.Subs[0].ID != chainsID || st.Subs[1].ID != manualID {
		t.Fatalf("groups %s %s", st.Subs[0].ID, st.Subs[1].ID)
	}
	if n := st.Subs[1].Nodes; n[0].Tag != "Hop" || n[1].Tag != "Germany" || n[2].Tag != "gRPC" {
		t.Fatalf("servers %+v", n)
	}
	if n := st.Subs[0].Nodes; n[0].Tag != "Hop → Germany" || st.Selected != "Hop → Germany" {
		t.Fatalf("chains %+v, selected %q", n, st.Selected)
	}
}

// "Proxy only": the core gets no TUN, only the local proxy.
func TestProxyOnly(t *testing.T) {
	s := newService(t, t.TempDir())
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic")); err != nil {
		t.Fatal(err)
	}
	build := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, _, _, _, err := s.buildLocked()
		if err != nil {
			t.Fatal(err)
		}
		return string(cfg)
	}
	s.opts.DisableTUN = false
	if !strings.Contains(build(), `"type": "tun"`) {
		t.Fatal("TUN mode without a tun inbound")
	}
	if err := s.SetProxyOnly(true); err != nil {
		t.Fatal(err)
	}
	if cfg := build(); strings.Contains(cfg, `"type": "tun"`) || !strings.Contains(cfg, `"type": "mixed"`) {
		t.Fatalf("proxy only:\n%s", cfg)
	}
	if !s.Status().Settings.ProxyOnly {
		t.Fatal("status")
	}
}
