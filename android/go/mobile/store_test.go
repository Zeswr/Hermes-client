package mobile

import (
	"encoding/json"
	"strings"
	"testing"

	"hermes/internal/subscription"
)

func nodes(t *testing.T, links string) []subscription.Node {
	t.Helper()
	r, err := subscription.Parse([]byte(links))
	if err != nil {
		t.Fatal(err)
	}
	return r.Nodes
}

// Two providers with a server of the same name: prefixed in the config,
// each gets its own "auto" group, the picked one is the selector default.
func TestBuild(t *testing.T) {
	a := nodes(t, "hy2://pw@a.example:443#Germany\nhy2://pw@b.example:443#Finland")
	b := nodes(t, "hy2://pw@c.example:443#Germany")
	s := &state{Subs: []sub{{ID: "A", Name: "One", Nodes: a}, {ID: "B", Name: "Two", Nodes: b}},
		SelSub: "A", SelNode: autoNode}
	built, err := s.build(tvSettings())
	if err != nil {
		t.Fatal(err)
	}
	if built.tags[nodeKey("A", "Germany")] != "One · Germany" || built.tags[nodeKey("B", "Germany")] != "Two · Germany" ||
		built.tags[nodeKey("A", autoNode)] != "auto-A" || built.tags[nodeKey("B", autoNode)] != "" || len(built.order) != 3 {
		t.Fatalf("tags %v order %v", built.tags, built.order)
	}
	var cfg struct {
		Inbounds  []map[string]any `json:"inbounds"`
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(built.cfg, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Outbounds[0]["default"] != "auto-A" || cfg.Outbounds[1]["tag"] != "auto-A" {
		t.Fatalf("selector/auto: %v %v", cfg.Outbounds[0], cfg.Outbounds[1])
	}
	tun := cfg.Inbounds[0]
	if tun["type"] != "tun" || tun["stack"] != nil || tun["strict_route"] != nil || tun["route_exclude_address"] == nil {
		t.Fatalf("android tun: %v", tun)
	}

	s.SelSub, s.SelNode = "B", "Gone"
	if sel, tag := s.selection(); sel.ID != "A" || tag != "Germany" {
		t.Fatalf("fallback selection %v %q", sel, tag)
	}
	if _, err := (&state{}).build(tvSettings()); err == nil {
		t.Fatal("built without servers")
	}
}

func TestFormValue(t *testing.T) {
	got := formValue("x=1&link=vless%3A%2F%2Fid%40h%3A443%3Fsecurity%3Dreality%26sni%3Dx%23My+Server%0Ahy2%3A%2F%2Fp%40h")
	want := "vless://id@h:443?security=reality&sni=x#My Server\nhy2://p@h"
	if got != want {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(pageHTML, "%s") {
		t.Fatal("page template lost its placeholders")
	}
}

// A chain of three: each server goes through the one before, the middle
// one is in the config only; the label shows every server's protocol.
func TestLongChain(t *testing.T) {
	n := nodes(t, "hy2://pw@a.example:443#A\nhy2://pw@b.example:443#B\nvless://2b5c1c3e-6c43-4a8b-9d4f-1e2a3b4c5d6e@c.example:443?security=reality&sni=x.com&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA#C")
	st = &state{Subs: []sub{{ID: "S", Name: "S", Nodes: n}}, SelSub: "S", SelNode: "A",
		Chains: []chain{{Hops: []nodeRef{{"S", "A"}, {"S", "B"}, {"S", "C"}}}}}
	b, err := st.build(tvSettings())
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(b.cfg, &cfg); err != nil {
		t.Fatal(err)
	}
	byTag := map[string]map[string]any{}
	for _, o := range cfg.Outbounds {
		byTag[o["tag"].(string)] = o
	}
	const name = "A → B → C"
	if mid := byTag[name+" · 2"]; mid == nil || mid["detour"] != "A" {
		t.Fatalf("middle %v", mid)
	}
	if last := byTag[name]; last == nil || last["detour"] != name+" · 2" || last["type"] != "vless" {
		t.Fatalf("last %v", last)
	}
	if b.tags[nodeKey(chainsID, name)] != name {
		t.Fatalf("tags %v", b.tags)
	}
	if l := st.chainLabel(name); l != "hy2 → hy2 → vless+reality" {
		t.Fatalf("label %q", l)
	}
}
