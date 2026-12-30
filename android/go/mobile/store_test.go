package mobile

import (
	"encoding/json"
	"strings"
	"testing"

	"hermes/internal/config"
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

// Ping goes by position: user nN must reach the server shown at that place,
// also after a chain whose middle server isn't in the list.
func TestPingOrder(t *testing.T) {
	s := &state{Subs: []sub{{ID: "S", Name: "One", Nodes: nodes(t, "hy2://pw@a.example:443#A\nhy2://pw@b.example:443#B\nhy2://pw@c.example:443#C")}},
		SelSub: "S", SelNode: "A",
		Chains: []chain{{Hops: []nodeRef{{"S", "A"}, {"S", "B"}, {"S", "C"}}}, {Hops: []nodeRef{{"S", "B"}, {"S", "C"}}}}}
	b, err := s.build(tvSettings())
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(b.cfg, &cfg); err != nil {
		t.Fatal(err)
	}
	to := map[any]any{}
	for _, r := range cfg.Route.Rules {
		if r["inbound"] == "ping-in" && r["outbound"] != nil {
			to[r["auth_user"]] = r["outbound"]
		}
	}
	shown := 0
	for i, k := range b.order {
		if k == "" {
			continue
		}
		shown++
		if got := to[config.PingUser(i)]; got != b.tags[k] {
			t.Errorf("%s is measured through %v", b.tags[k], got)
		}
	}
	oldSt, oldRun, oldSet := st, run, settings
	st, run, settings = s, b, tvSettings()
	defer func() { st, run, settings = oldSt, oldRun, oldSet }()
	if p, err := pendingLocked(); err != nil || len(p.fresh) != 0 || len(p.renamed) != 0 {
		t.Errorf("pending right after the build: %+v %v", p, err)
	}
	old := s.Subs[0].Nodes[0]
	renamed, err := subscription.WithTag(old, "Another name")
	if err != nil {
		t.Fatal(err)
	}
	s.Subs[0].Nodes = append(s.Subs[0].Nodes, append(nodes(t, "hy2://pw@d.example:443#D"), renamed)...)
	p, err := pendingLocked()
	if err != nil || len(p.fresh) != 1 || p.fresh[0] != nodeKey(s.Subs[0].ID, "D") || len(p.nodes) != 1 ||
		p.renamed[nodeKey(s.Subs[0].ID, "Another name")] != nodeKey(s.Subs[0].ID, old.Tag) || p.needsReload() {
		t.Errorf("a new server and a renamed one: %+v %v", p, err)
	}
	// that core starts next to another
	cfg2, err := config.Build(p.c, p.nodes)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		stop, err := startPingCore(cfg2)
		if err != nil {
			t.Fatal(err)
		}
		stop()
	}
	if shown != 5 || len(to) != len(b.order) {
		t.Fatalf("shown %d, order %d, ping users %d", shown, len(b.order), len(to))
	}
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

// A renamed server keeps the rules that send traffic to it or to a chain
// with it: they name servers, and one that is gone blocks the traffic.
func TestEditNodeRules(t *testing.T) {
	oldSt, oldDir := st, dataDir
	defer func() { st, dataDir = oldSt, oldDir }()
	dataDir = t.TempDir()
	rule := func(sub, tag string) config.RouteRule {
		return config.RouteRule{Name: tag, Enabled: true, Action: config.ActionServer, Server: &config.ServerRef{Sub: sub, Tag: tag}}
	}
	st = &state{Subs: []sub{{ID: manualID, Nodes: nodes(t, "hy2://pw@a.example:443#A\nhy2://pw@b.example:443#B")}},
		Chains:   []chain{{Hops: []nodeRef{{manualID, "A"}, {manualID, "B"}}}},
		SelSub:   chainsID,
		SelNode:  "A → B",
		Profiles: []config.Profile{{ID: "p", Name: "p", Rules: []config.RouteRule{rule(manualID, "A"), rule(chainsID, "A → B")}}}}
	if _, err := EditNode(manualID, "A", "hy2://pw@c.example:443#C"); err != nil {
		t.Fatal(err)
	}
	r := st.Profiles[0].Rules
	if r[0].Server.Tag != "C" || r[1].Server.Tag != "C → B" || st.SelNode != "C → B" {
		t.Fatalf("rules %v %v, selected %q", r[0].Server, r[1].Server, st.SelNode)
	}
}

// The device ID returns with an Android file only, as on Windows.
func TestBackupDevice(t *testing.T) {
	oldSt, oldDir := st, dataDir
	defer func() { st, dataDir = oldSt, oldDir }()
	fresh := func() {
		dataDir = t.TempDir()
		st = loadState()
		st.deviceID()
	}
	fresh()
	id := st.DeviceID
	if err := SetDevice(false, "My phone"); err != nil {
		t.Fatal(err)
	}
	if err := SetSubSettings(true, 60, false, ""); err != nil {
		t.Fatal(err)
	}
	file := ExportAll()
	fresh()
	if err := ImportAll(file); err != nil {
		t.Fatal(err)
	}
	if st.DeviceID != id || !st.SubSettings.HideDevice || st.SubSettings.DeviceModel != "My phone" {
		t.Errorf("own file: %q %+v", st.DeviceID, st.SubSettings)
	}
	fresh()
	if err := ImportAll(strings.Replace(file, `"os": "android"`, `"os": "windows"`, 1)); err != nil {
		t.Fatal(err)
	}
	if st.DeviceID == id || st.DeviceID == "" || st.SubSettings.DeviceModel != "" {
		t.Errorf("a PC's file: %q %+v", st.DeviceID, st.SubSettings)
	}
}
