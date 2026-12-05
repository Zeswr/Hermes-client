package mobile

import (
	"testing"

	"hermes/internal/config"
)

// A rule through an XHTTP server keeps Xray running while another server is
// picked; a change of the rule's server (gone) shows in ruleServers.
func TestRuleServerXray(t *testing.T) {
	n := nodes(t, "hy2://pw@a.example:443#A\n"+
		"vless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@x.example:443?type=xhttp&security=tls&sni=x.example&encryption=none#X")
	rule := config.RouteRule{Name: "r", Enabled: true, Action: config.ActionServer,
		Server: &config.ServerRef{Sub: "S", Tag: "X"}, Domains: []string{"example.com"}}
	st = &state{Subs: []sub{{ID: "S", Name: "S", Nodes: n}}, SelSub: "S", SelNode: "A",
		Profiles: []config.Profile{{ID: "p", Name: "p", Rules: []config.RouteRule{rule}}}, ActiveProfile: "p"}
	b, err := st.build(tvSettings())
	if err != nil {
		t.Fatal(err)
	}
	if b.xray == nil || len(b.xray.Servers) != 1 {
		t.Fatalf("xray %+v", b.xray)
	}
	if xrayServesLocked(b, b.selected) {
		t.Fatal("A goes through Xray")
	}
	if !xrayWantedLocked(b, b.selected) {
		t.Fatal("Xray off while a rule needs X")
	}
	if b.rules[nodeKey("S", "X")] == "" {
		t.Fatalf("rules %v", b.rules)
	}
	st.Subs[0].Nodes = st.Subs[0].Nodes[:1] // X is gone
	if now := st.ruleServers(); now[nodeKey("S", "X")] != "" {
		t.Fatalf("gone server still there: %v", now)
	}
	// a chain whose last server goes through Xray (hy2 → xhttp)
	st.Subs[0].Nodes = n
	st.Chains = []chain{{Hops: []nodeRef{{"S", "A"}, {"S", "X"}}}}
	name := st.chainViews()[0].name
	st.Profiles[0].Rules[0].Server = &config.ServerRef{Sub: chainsID, Tag: name}
	b, err = st.build(tvSettings())
	if err != nil {
		t.Fatal(err)
	}
	if xrayServesLocked(b, b.selected) || !xrayWantedLocked(b, b.selected) || b.rules[nodeKey(chainsID, name)] == "" {
		t.Fatalf("chain rule: xray %+v rules %v", b.xray, b.rules)
	}

	// Xray first (xhttp → hy2) and in the middle (hy2 → xhttp → hy2)
	n3 := append(n, nodes(t, "hy2://pw@c.example:443#C")...)
	st.Subs[0].Nodes = n3
	for _, hops := range [][]nodeRef{{{"S", "X"}, {"S", "A"}}, {{"S", "A"}, {"S", "X"}, {"S", "C"}}} {
		st.Chains = []chain{{Hops: hops}}
		name := st.chainViews()[0].name
		st.Profiles[0].Rules[0].Server = &config.ServerRef{Sub: chainsID, Tag: name}
		b, err = st.build(tvSettings())
		if err != nil {
			t.Fatal(err)
		}
		if !xrayWantedLocked(b, b.selected) || b.rules[nodeKey(chainsID, name)] == "" {
			t.Fatalf("chain %s: xray %+v rules %v", name, b.xray, b.rules)
		}
	}

	st.Profiles[0].Rules = nil
	if b2, _ := st.build(tvSettings()); xrayWantedLocked(b2, b2.selected) {
		t.Fatal("Xray wanted without rules")
	}
}
