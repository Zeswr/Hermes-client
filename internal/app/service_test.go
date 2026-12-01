package app

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hermes/internal/config"
	"hermes/internal/core"
	"hermes/internal/i18n"
	"hermes/internal/subscription"
)

func fixtureLinks(t *testing.T, names ...string) string {
	t.Helper()
	var lines []string
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join("..", "subscription", "testdata", "links", n+".link"))
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, strings.TrimSpace(string(b)))
	}
	return strings.Join(lines, "\n")
}

func newService(t *testing.T, dir string) *Service {
	t.Helper()
	s, err := New(Options{DataDir: dir, Binary: "unused.exe", DisableTUN: true})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFirstRunPersistsSecrets(t *testing.T) {
	dir := t.TempDir()
	s := newService(t, dir)
	pw := s.p.Settings.SocksPassword
	if len(pw) != 12 || s.p.Settings.ClashSecret == "" || !s.p.Settings.Routing.Enabled || s.p.Settings.PingPort == 0 {
		t.Fatalf("defaults: %+v", s.p.Settings)
	}
	if again := newService(t, dir); again.p.Settings.SocksPassword != pw {
		t.Fatal("password changed between runs")
	}
}

func TestImportSelectSettings(t *testing.T) {
	dir := t.TempDir()
	s := newService(t, dir)
	var events []string
	s.SetEmitter(func(name string, _ any) { events = append(events, name) })

	if err := s.Connect(); err == nil || !strings.Contains(err.Error(), "импортируйте") {
		t.Fatalf("Connect without subscription: %v", err)
	}

	res, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "hy2_userpass", "vless_reality") + "\nss://x@y:1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "links" || res.Nodes != 3 || len(res.Skipped) != 1 {
		t.Fatalf("import: %+v", res)
	}
	st := s.Status()
	sub1 := res.SubID
	if len(st.Subs) != 1 || len(st.Subs[0].Nodes) != 3 || st.Selected != "Germany" || st.SelectedSub != sub1 ||
		st.Subs[0].URL != "" || st.Subs[0].Skipped != 1 || !st.Subs[0].Selected || !st.Subs[0].Manual || sub1 != manualID {
		t.Fatalf("status: %+v", st)
	}
	if st.State != core.StateStopped || st.Error != nil {
		t.Fatalf("state %s, error %+v", st.State, st.Error)
	}

	if err := s.SelectNode(sub1, "Netherlands VLESS"); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(sub1, "nope"); err == nil {
		t.Fatal("selected a missing node")
	}

	if err := s.SetMTU(1234); err == nil {
		t.Fatal("accepted MTU 1234")
	}
	if err := s.SetMTU(1500); err != nil {
		t.Fatal(err)
	}
	bad := config.Profile{Name: "x", Rules: []config.RouteRule{{Name: "x", Enabled: true, Action: config.ActionDirect, Ports: []string{"99999"}}}}
	if _, err := s.SaveProfile(bad); err == nil {
		t.Fatal("accepted an invalid rule")
	}
	if _, err := s.SaveProfile(config.Profile{Name: "  "}); err == nil {
		t.Fatal("accepted a profile without a name")
	}
	gamesID, err := s.SaveProfile(config.Profile{Name: " Games ", RemoteDNSForAll: true, Rules: []config.RouteRule{
		{Name: " bank ", Enabled: true, Action: config.ActionDirect, Processes: []string{" bank.exe ", ""}}}})
	if err != nil || gamesID == "" {
		t.Fatal(err)
	}
	if err := s.SetActiveProfile(gamesID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetActiveProfile("nope"); err == nil {
		t.Fatal("activated a missing profile")
	}
	want := config.Profile{ID: gamesID, Name: "Games", RemoteDNSForAll: true, Rules: []config.RouteRule{
		{Name: "bank", Enabled: true, Action: config.ActionDirect, Processes: []string{"bank.exe"}}}}
	oldPw := s.Status().SocksURL
	if err := s.RegenerateSocksPassword(); err != nil || s.Status().SocksURL == oldPw {
		t.Fatalf("regenerate: %v", err)
	}
	if len(events) == 0 {
		t.Error("no status events emitted")
	}

	// everything survives a restart
	st = newService(t, dir).Status()
	if st.Selected != "Netherlands VLESS" || len(st.Subs[0].Nodes) != 3 || st.Settings.MTU != 1500 ||
		st.ActiveProfile != gamesID || len(st.Profiles) != 3 || !reflect.DeepEqual(st.Profiles[2], want) {
		t.Fatalf("after reload: selected=%q active=%q profiles=%+v mtu=%d", st.Selected, st.ActiveProfile, st.Profiles, st.Settings.MTU)
	}
	// the active profile feeds the config; deleting it falls back to the first
	if r := newService(t, dir).settingsLocked().Routing; !r.Enabled || !r.RemoteDNSForAll || len(r.Rules) != 1 {
		t.Fatalf("routing from profile: %+v", r)
	}
	if err := s.DeleteProfile(gamesID); err != nil || s.Status().ActiveProfile != config.ProfileRU {
		t.Fatalf("delete active: %v %s", err, s.Status().ActiveProfile)
	}
	if err := s.DeleteProfile(config.ProfileProxyAll); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProfile(config.ProfileRU); err == nil {
		t.Fatal("deleted the last profile")
	}
	if !strings.HasPrefix(st.SocksURL, "socks5://hermes:") || st.SocksURL == oldPw {
		t.Fatalf("socks url %q", st.SocksURL)
	}

	// more pasted links join the same group; a taken name gets a number
	if _, err := s.ImportSubscription(fixtureLinks(t, "vless_grpc", "hy2_basic")); err != nil {
		t.Fatal(err)
	}
	names := func() []string {
		var out []string
		for _, n := range s.Status().Subs[0].Nodes {
			out = append(out, n.Tag)
		}
		return out
	}
	if st := s.Status(); len(st.Subs) != 1 || st.Selected != "Netherlands VLESS" ||
		!reflect.DeepEqual(names(), []string{"Germany", "Netherlands", "Netherlands VLESS", "gRPC", "Germany 2"}) {
		t.Fatalf("after second paste: %v %+v", names(), st)
	}
	// servers of the group move and delete one by one
	if err := s.MoveNode(manualID, "Germany 2", -1); err != nil {
		t.Fatal(err)
	}
	if n := names(); n[3] != "Germany 2" || n[4] != "gRPC" {
		t.Fatalf("after move: %v", n)
	}
	if err := s.DeleteNode(manualID, "Netherlands VLESS"); err != nil { // the selected one
		t.Fatal(err)
	}
	if st := s.Status(); st.Selected != "Germany" || len(st.Subs[0].Nodes) != 4 {
		t.Fatalf("after delete: %+v", st)
	}
	for _, tag := range []string{"Germany", "Netherlands", "Germany 2", "gRPC"} {
		if err := s.DeleteNode(manualID, tag); err != nil {
			t.Fatal(err)
		}
	}
	if st := s.Status(); len(st.Subs) != 0 {
		t.Fatalf("empty group must go: %+v", st.Subs)
	}
}

func TestImportErrors(t *testing.T) {
	s := newService(t, t.TempDir())
	for _, in := range []string{"", "   ", "garbage that is not a subscription", "http://127.0.0.1:1/sub"} {
		if _, err := s.ImportSubscription(in); err == nil {
			t.Errorf("ImportSubscription(%q) succeeded", in)
		}
	}
	if err := s.RefreshSubscription("nope"); err == nil {
		t.Error("refresh of a missing subscription succeeded")
	}
	res, _ := s.ImportSubscription(fixtureLinks(t, "hy2_basic"))
	if err := s.DeleteNode(res.SubID, "nope"); err == nil {
		t.Error("deleted a missing server")
	}
	if err := s.RefreshSubscription(res.SubID); err == nil {
		t.Error("refresh without URL succeeded")
	}
	if err := s.RenameSubscription(res.SubID, " "); err == nil {
		t.Error("empty name accepted")
	}
}

func TestClashFromConfig(t *testing.T) {
	cases := map[string]string{
		`{"experimental":{"clash_api":{"external_controller":"127.0.0.1:9090","secret":"x"}}}`: "127.0.0.1:9090",
		`{"experimental":{"clash_api":{"external_controller":"0.0.0.0:9090"}}}`:                "127.0.0.1:9090",
		`{"experimental":{"clash_api":{"external_controller":":9090"}}}`:                       "127.0.0.1:9090",
		`{}`: "",
	}
	for in, want := range cases {
		if got, _ := clashFromConfig([]byte(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestAutostartTask(t *testing.T) {
	x := taskXML(`C:\Games & Apps\Hermes\hermes.exe`, "S-1-5-21-1")
	var task struct {
		Settings struct {
			Limit      string `xml:"ExecutionTimeLimit"`
			NoBattery  bool   `xml:"DisallowStartIfOnBatteries"`
			StopOnBatt bool   `xml:"StopIfGoingOnBatteries"`
		}
		Command   string `xml:"Actions>Exec>Command"`
		Arguments string `xml:"Actions>Exec>Arguments"`
		RunLevel  string `xml:"Principals>Principal>RunLevel"`
		User      string `xml:"Triggers>LogonTrigger>UserId"`
	}
	// encoding/xml refuses the UTF-16 declaration; the rest is what matters
	body := x[strings.Index(x, "?>")+2:]
	if err := xml.Unmarshal([]byte(body), &task); err != nil {
		t.Fatal(err)
	}
	if task.Command != `C:\Games & Apps\Hermes\hermes.exe` || task.Arguments != "--autostart" ||
		task.RunLevel != "HighestAvailable" || task.User != "S-1-5-21-1" ||
		task.Settings.Limit != "PT0S" || task.Settings.NoBattery || task.Settings.StopOnBatt {
		t.Fatalf("%+v", task)
	}
	if got := decodeText([]byte{0xFF, 0xFE, 'o', 0, 'k', 0}); got != "ok" {
		t.Fatalf("utf-16: %q", got)
	}
}

// Earlier state files: v1 had a routing switch and a process list, v2 one
// rule list with an on/off switch. Both become profiles.
func TestMigrateRouting(t *testing.T) {
	cases := map[string]struct {
		settings  string
		active    string
		ruRules   int
		remoteDNS bool
	}{
		"v1 off": {`"routing":false,"remote_dns_for_all":true,"direct_processes":["bank.exe"]`, config.ProfileProxyAll, 4, true},
		"v1 on":  {`"routing":true`, config.ProfileRU, 3, false},
		"v2 on": {`"routing_rules":{"enabled":true,"remote_dns_for_all":true,"rules":[
			{"name":"x","enabled":true,"action":"direct","ports":["22"]}]}`, config.ProfileRU, 1, true},
		"v2 off": {`"routing_rules":{"enabled":false,"rules":[]}`, config.ProfileProxyAll, 0, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			old := `{"settings":{` + c.settings + `,"mtu":9000,"mixed_port":65081,"socks_password":"abcdefghijkm","clash_port":65090,"clash_secret":"s"}}`
			if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(old), 0o600); err != nil {
				t.Fatal(err)
			}
			s := newService(t, dir)
			st := s.Status()
			ru := st.Profiles[0]
			if st.ActiveProfile != c.active || len(st.Profiles) != 2 || ru.ID != config.ProfileRU ||
				len(ru.Rules) != c.ruRules || ru.RemoteDNSForAll != c.remoteDNS {
				t.Fatalf("migrated: active=%s %+v", st.ActiveProfile, st.Profiles)
			}
			if name == "v1 off" && ru.Rules[0].Processes[0] != "bank.exe" {
				t.Fatalf("process rule: %+v", ru.Rules[0])
			}
			if s.p.Settings.PingPort != config.DefaultPingPort || s.p.Settings.SocksPassword != "abcdefghijkm" || st.Language != "en" {
				t.Fatalf("settings: %+v lang=%s", s.p.Settings, st.Language)
			}
		})
	}
}

func TestSetLanguage(t *testing.T) {
	defer i18n.Set(i18n.RU)
	dir := t.TempDir()
	s := newService(t, dir)
	if err := s.SetLanguage("de"); err != nil || i18n.Lang() != i18n.EN {
		t.Fatal("unknown language must fall back to English")
	}
	if err := s.Connect(); err == nil || err.Error() != "import a subscription first" {
		t.Fatalf("English error expected: %v", err)
	}
	s.SetLanguage("ru")
	if newService(t, dir).Language() != "ru" {
		t.Fatal("language not saved")
	}
}

// Two providers: servers of both go into one config; a name used by both
// gets the subscription name in front in the config, not in the list.
func TestSubscriptionsFromURLs(t *testing.T) {
	bodies := map[string]string{
		"/a": fixtureLinks(t, "hy2_basic", "vless_reality"),
		"/b": fixtureLinks(t, "hy2_basic", "vless_grpc"),
	}
	titles := map[string]string{"/a": "base64:SGVybWVzIFZQTg==", "/b": ""}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if titles[r.URL.Path] != "" {
			w.Header().Set("Profile-Title", titles[r.URL.Path])
			w.Header().Set("Subscription-Userinfo", "upload=1; download=2; total=30; expire=1800000000")
		}
		fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte(bodies[r.URL.Path])))
	}))
	defer srv.Close()
	defer subscription.TrustTestServer(srv.Client().Transport)()

	dir := t.TempDir()
	s := newService(t, dir)
	a, err := s.ImportSubscription(srv.URL + "/a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.ImportSubscription(srv.URL + "/b")
	if err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if a.Name != "Hermes VPN" || b.Name != "127.0.0.1" || len(st.Subs) != 2 || st.SelectedSub != a.SubID {
		t.Fatalf("names %q %q, status %+v", a.Name, b.Name, st)
	}

	if i := st.Subs[0].Info; i == nil || i.Total != 30 || i.Expire != 1800000000 || st.Subs[1].Info != nil {
		t.Fatalf("user info: %+v %+v", st.Subs[0].Info, st.Subs[1].Info)
	}
	nodes, keys, groups, err := s.p.configNodes()
	if err != nil {
		t.Fatal(err)
	}
	wantGroups := []config.AutoGroup{
		{Tag: autoTag(a.SubID), Outbounds: []string{"Hermes VPN · Germany", "Netherlands VLESS"}},
		{Tag: autoTag(b.SubID), Outbounds: []string{"127.0.0.1 · Germany", "gRPC"}},
	}
	if !reflect.DeepEqual(groups, wantGroups) {
		t.Fatalf("auto groups %+v", groups)
	}
	var tags []string
	for _, n := range nodes {
		tags = append(tags, n.Tag)
	}
	want := []string{"Hermes VPN · Germany", "Netherlands VLESS", "127.0.0.1 · Germany", "gRPC"}
	if !reflect.DeepEqual(tags, want) || keys[2] != nodeKey(b.SubID, "Germany") {
		t.Fatalf("config tags %q", tags)
	}

	// the other provider's server is selected by its own name
	if err := s.SelectNode(b.SubID, "Germany"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	cfg, _, _, _, err := s.buildLocked()
	s.mu.Unlock()
	if err != nil || !strings.Contains(string(cfg), `"default": "127.0.0.1 · Germany"`) {
		t.Fatalf("selector default: %v\n%s", err, cfg)
	}
	// "Auto" of a subscription: the selector points at its urltest group
	if err := s.SelectNode(b.SubID, AutoNode); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	cfg, _, _, _, err = s.buildLocked()
	s.mu.Unlock()
	if err != nil || !strings.Contains(string(cfg), `"default": "`+autoTag(b.SubID)+`"`) {
		t.Fatalf("auto default: %v\n%s", err, cfg)
	}

	// importing the same link again refreshes that subscription, no duplicate
	bodies["/a"] = fixtureLinks(t, "hy2_hopping")
	if r, err := s.ImportSubscription(srv.URL + "/a"); err != nil || r.SubID != a.SubID {
		t.Fatalf("re-import: %+v %v", r, err)
	}
	if err := s.RenameSubscription(b.SubID, "Other VPN"); err != nil {
		t.Fatal(err)
	}
	bodies["/b"] = fixtureLinks(t, "vless_grpc")
	if err := s.RefreshSubscription(b.SubID); err != nil {
		t.Fatal(err)
	}
	st = newService(t, dir).Status()
	if len(st.Subs) != 2 || st.Subs[0].Nodes[0].Tag != "Hop" || st.Subs[1].Name != "Other VPN" ||
		len(st.Subs[1].Nodes) != 1 || st.Selected != "Hop" {
		// Germany left subscription b, so the selection falls back to the first server
		t.Fatalf("after refresh: %+v", st)
	}
}

// Earlier versions kept one subscription at the top level.
func TestMigrateSingleSubscription(t *testing.T) {
	dir := t.TempDir()
	r, _ := subscription.Parse([]byte(fixtureLinks(t, "hy2_basic", "vless_reality")))
	raw, _ := json.Marshal(r)
	old := `{"settings":{"selected":"Netherlands VLESS","socks_password":"abcdefghijkm","clash_secret":"s"},
	  "subscription_url":"https://sub.example.com/abc","subscription":` + string(raw) + `}`
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	st := newService(t, dir).Status()
	if len(st.Subs) != 1 || st.Subs[0].Name != "sub.example.com" || st.Subs[0].URL != "https://sub.example.com/abc" ||
		st.Selected != "Netherlands VLESS" || len(st.Subs[0].Nodes) != 2 {
		t.Fatalf("migrated: %+v", st)
	}
}

// A made-up name (the link's host) gives way to the panel's title on
// refresh; a name the user typed does not.
func TestSubscriptionTitleOnRefresh(t *testing.T) {
	title := ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if title != "" {
			w.Header().Set("Profile-Title", title)
		}
		fmt.Fprint(w, fixtureLinks(t, "hy2_basic"))
	}))
	defer srv.Close()
	defer subscription.TrustTestServer(srv.Client().Transport)()
	s := newService(t, t.TempDir())
	res, err := s.ImportSubscription(srv.URL + "/sub")
	if err != nil || res.Name != "127.0.0.1" {
		t.Fatalf("%+v %v", res, err)
	}
	// saved by v4: host name without the auto flag
	s.p.Subs[0].AutoName = false

	title = "base64:SGVybWVzIFZQTg=="
	if err := s.RefreshSubscription(res.SubID); err != nil || s.Status().Subs[0].Name != "Hermes VPN" {
		t.Fatalf("title not applied: %q %v", s.Status().Subs[0].Name, err)
	}
	if err := s.RenameSubscription(res.SubID, "Mine"); err != nil {
		t.Fatal(err)
	}
	title = "Other"
	if _, err := s.ImportSubscription(srv.URL + "/sub"); err != nil || s.Status().Subs[0].Name != "Mine" {
		t.Fatalf("user name overwritten: %q %v", s.Status().Subs[0].Name, err)
	}
}

// Secrets are stored encrypted; the plaintext file of earlier versions is
// converted once and removed. A state that can't be decrypted is an error,
// never silently replaced by a fresh one.
func TestStateEncrypted(t *testing.T) {
	dir := t.TempDir()
	old := `{"settings":{"socks_password":"PlainSecret99","clash_secret":"s"}}`
	os.WriteFile(filepath.Join(dir, "state.json"), []byte(old), 0o600)

	s := newService(t, dir)
	if s.p.Settings.SocksPassword != "PlainSecret99" {
		t.Fatal("legacy state not read")
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); !os.IsNotExist(err) {
		t.Fatal("plaintext state.json left behind")
	}
	enc, err := os.ReadFile(filepath.Join(dir, "state.dat"))
	if err != nil || strings.Contains(string(enc), "PlainSecret99") {
		t.Fatalf("state.dat missing or not encrypted: %v", err)
	}
	if newService(t, dir).p.Settings.SocksPassword != "PlainSecret99" {
		t.Fatal("encrypted state not read back")
	}

	os.WriteFile(filepath.Join(dir, "state.dat"), []byte("garbage"), 0o600)
	if _, err := New(Options{DataDir: dir, Binary: "unused.exe"}); err == nil {
		t.Fatal("undecryptable state accepted")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "state.dat")); string(b) != "garbage" {
		t.Fatal("undecryptable state overwritten")
	}
}

// What the kill switch lets through comes from the running config (TUN
// addresses) and the active profile's direct rules — only what WFP can
// express: apps by full path, IP prefixes.
func TestKillSwitchConfig(t *testing.T) {
	s := newService(t, t.TempDir())
	id, err := s.SaveProfile(config.Profile{Name: "ks", Rules: []config.RouteRule{
		{Name: "a", Enabled: true, Action: config.ActionDirect, Processes: []string{`C:\Games\game.exe`, "telegram.exe"}},
		{Name: "b", Enabled: true, Action: config.ActionDirect, IPs: []string{"203.0.113.5", "10.1.0.0/16", "geoip:ru"}},
		{Name: "off", Enabled: false, Action: config.ActionDirect, IPs: []string{"198.51.100.0/24"}},
		{Name: "proxy", Enabled: true, Action: config.ActionProxy, IPs: []string{"192.0.2.0/24"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetActiveProfile(id); err != nil {
		t.Fatal(err)
	}
	cfg := []byte(`{"inbounds":[{"type":"tun","address":["172.19.0.1/30","fdfe:dcba:9876::1/126"]},{"type":"mixed"}]}`)
	s.mu.Lock()
	kc, folders := s.killSwitchConfigLocked(cfg)
	s.mu.Unlock()
	if len(folders) != 0 {
		t.Errorf("folders %v", folders)
	}
	if len(kc.TunLocal) != 2 || kc.TunLocal[0].String() != "172.19.0.1/30" {
		t.Errorf("tun %v", kc.TunLocal)
	}
	if len(kc.DirectApps) != 1 || kc.DirectApps[0] != `C:\Games\game.exe` {
		t.Errorf("apps %v (a bare exe name can't be matched by WFP)", kc.DirectApps)
	}
	if fmt.Sprint(kc.DirectNets) != "[203.0.113.5/32 10.1.0.0/16]" {
		t.Errorf("nets %v", kc.DirectNets)
	}
	if kc.CoreExe != "unused.exe" {
		t.Errorf("core %q", kc.CoreExe)
	}
}

// A folder in a direct rule: the kill switch lets through every program
// found inside it (WFP knows exact paths only).
func TestKillSwitchFolderExes(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{`a.exe`, `sub\b.EXE`, `sub\readme.txt`, `sub\deep\c.exe`} {
		p := filepath.Join(root, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	got := exesIn([]string{root + `\`})
	if len(got) != 3 {
		t.Fatalf("exes %v", got)
	}
	for _, p := range got {
		if !strings.EqualFold(filepath.Ext(p), ".exe") {
			t.Errorf("not an exe: %s", p)
		}
	}
	if exesIn([]string{`C:\definitely\missing\`}) != nil {
		t.Error("missing folder must give nothing")
	}
}
