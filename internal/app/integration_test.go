//go:build integration

package app

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hermes/internal/config"
	"hermes/internal/core"
)

// Full app flow on the real core with DisableTUN (mixed inbound only).
// The fixture servers are fake, so traffic can't pass; this checks config
// generation, start/stop, selection through the Clash API and status.
func TestConnectFlowWithoutTUN(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	const mixed, clash = 65084, 65094 // own ports: packages run in parallel
	for _, p := range []string{"127.0.0.1:65084", "127.0.0.1:65094", "127.0.0.1:65093"} {
		l, err := net.Listen("tcp", p)
		if err != nil {
			t.Skipf("%s busy", p)
		}
		l.Close()
	}

	s, err := New(Options{DataDir: t.TempDir(), Binary: bin, DisableTUN: true, MixedPort: mixed, ClashPort: clash, PingPort: 65093})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	if st := s.Status(); st.Error != nil || st.CoreVersion == "" {
		t.Fatalf("startup: %+v", st.Error)
	}

	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic", "hy2_userpass", "vless_reality")); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if st := s.Status(); st.State != core.StateRunning || st.SocksURL != "socks5://hermes:"+s.p.Settings.SocksPassword+"@127.0.0.1:65084" {
		t.Fatalf("status %s %s", st.State, st.SocksURL)
	}
	// no rule-sets yet: the core runs without routing instead of failing
	if st := s.Status(); len(st.MissingLists) != 2 {
		t.Fatalf("lists should be missing until downloaded: %v", st.MissingLists)
	}

	if err := s.SelectNode(s.Status().SelectedSub, "Netherlands VLESS"); err != nil {
		t.Fatal(err)
	}
	g, err := s.clash.Group(t.Context(), "proxy-out")
	if err != nil || g.Now != "Netherlands VLESS" {
		t.Fatalf("selector now %v, %v", g, err)
	}

	// settings change restarts the core with the new config
	if err := s.SetActiveProfile(config.ProfileProxyAll); err != nil {
		t.Fatalf("SetActiveProfile: %v", err)
	}
	if st := s.Status(); len(st.MissingLists) != 0 {
		t.Fatalf("routing off needs no lists: %v", st.MissingLists)
	}
	if st := s.Status(); st.State != core.StateRunning {
		t.Fatalf("after settings: %s %+v", st.State, st.Error)
	}
	if g, err := s.clash.Group(t.Context(), "proxy-out"); err != nil || g.Now != "Netherlands VLESS" {
		t.Fatalf("selection lost on restart: %+v, %v", g, err)
	}

	if _, err := s.Connections(); err != nil {
		t.Fatal(err)
	}
	if err := s.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.State != core.StateStopped || s.p.WasConnected {
		t.Fatalf("after disconnect: %s", st.State)
	}
	if _, err := s.PingNodes(); err == nil {
		t.Fatal("ping without core succeeded")
	}
}

// The core dies while connected (crash, killed from Task Manager): Hermes
// brings it back by itself; after Disconnect nothing restarts it.
func TestAutoReconnectAfterCrash(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	s, err := New(Options{DataDir: t.TempDir(), Binary: bin, DisableTUN: true, MixedPort: 65084, ClashPort: 65094, PingPort: 65093})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic")); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(); err != nil {
		t.Fatal(err)
	}
	killCore := func() int {
		pid := s.mgr.PID()
		p, err := os.FindProcess(pid) // our own child, nothing else
		if err != nil || pid == 0 {
			t.Fatalf("no core pid: %v", err)
		}
		p.Kill()
		return pid
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timeout waiting for %s: %+v", what, s.Status())
	}

	old := killCore()
	waitFor("reconnect scheduled", func() bool { return s.Status().Reconnecting })
	waitFor("core back", func() bool {
		return s.Status().State == core.StateRunning && s.mgr.PID() != 0 && s.mgr.PID() != old
	})
	if st := s.Status(); st.Reconnecting {
		t.Fatal("still marked reconnecting")
	}

	// disconnect while a reconnect is pending: plain "disconnected", no restart
	killCore()
	waitFor("reconnect scheduled again", func() bool { return s.Status().Reconnecting })
	if err := s.Disconnect(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // longer than the first retry delay
	if st := s.Status(); st.State != core.StateStopped || st.Reconnecting {
		t.Fatalf("restarted after disconnect: %+v", st)
	}
}

// Adding or removing servers other than the one in use must not restart the
// core; picking a new one or losing the current one does.
func TestNoRestartForOtherServers(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	s, err := New(Options{DataDir: t.TempDir(), Binary: bin, DisableTUN: true, MixedPort: 65084, ClashPort: 65094, PingPort: 65093})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic")); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(); err != nil {
		t.Fatal(err)
	}
	pid := s.mgr.PID()

	if _, err := s.ImportSubscription(fixtureLinks(t, "vless_grpc", "hy2_hopping")); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); s.mgr.PID() != pid || st.State != core.StateRunning || !st.PendingServers {
		t.Fatalf("import restarted the core or lost pending flag: pid %d→%d %+v", pid, s.mgr.PID(), st)
	}
	if err := s.DeleteNode(manualID, "Hop"); err != nil {
		t.Fatal(err)
	}
	if s.mgr.PID() != pid {
		t.Fatal("deleting another server restarted the core")
	}

	// picking a server the running core doesn't have: restart, pending gone
	if err := s.SelectNode(manualID, "gRPC"); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); s.mgr.PID() == pid || st.State != core.StateRunning || st.PendingServers {
		t.Fatalf("select of a new server: pid %d→%d %+v", pid, s.mgr.PID(), st)
	}
	pid = s.mgr.PID()
	// removing the server in use: the core has the next one, so its selector
	// switches live, no restart
	if err := s.DeleteNode(manualID, "gRPC"); err != nil {
		t.Fatal(err)
	}
	g, err := s.clash.Group(t.Context(), "proxy-out")
	if st := s.Status(); err != nil || s.mgr.PID() != pid || st.Selected != "Germany" || g.Now != "Germany" {
		t.Fatalf("delete of the server in use: pid %d→%d, selector %v %v, %+v", pid, s.mgr.PID(), g, err, st)
	}

	// "Auto" over the group's servers: another import, a restart to take it,
	// then the selector points at the urltest group
	if _, err := s.ImportSubscription(fixtureLinks(t, "vless_grpc")); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(manualID, AutoNode); err != nil {
		t.Fatal(err)
	}
	g, err = s.clash.Group(t.Context(), "proxy-out")
	if err != nil || g.Now != autoTag(manualID) {
		t.Fatalf("auto: selector %+v %v", g, err)
	}
	// ping measures servers added since the start without a restart
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_hopping")); err != nil {
		t.Fatal(err)
	}
	// Auto's group must hold the new one too, so that restarted already;
	// with a server picked it waits for the ping
	if err := s.SelectNode(manualID, "Germany"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportSubscription("hy2://pw@192.0.2.9:443#Later"); err != nil {
		t.Fatal(err)
	}
	pid = s.mgr.PID()
	res, err := s.PingNodes()
	if _, ok := res[nodeKey(manualID, "Later")]; err != nil || !ok || s.mgr.PID() != pid || s.Status().Selected != "Germany" {
		t.Fatalf("ping left a new server out or restarted the core: %v %v, pid %d→%d", res, err, pid, s.mgr.PID())
	}
	if err := s.SelectNode(manualID, AutoNode); err != nil {
		t.Fatal(err)
	}
	pid = s.mgr.PID()
	// picking a server and back: all in the running core, no restart
	if err := s.SelectNode(manualID, "gRPC"); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(manualID, AutoNode); err != nil {
		t.Fatal(err)
	}
	// the fixture servers don't exist, so the group never picks one (AutoNow
	// stays empty); with real ones it's checked by hand
	if st := s.Status(); s.mgr.PID() != pid || st.Selected != AutoNode || st.AutoNow != "" {
		t.Fatalf("auto: pid %d→%d, %+v", pid, s.mgr.PID(), st)
	}
}

// A start that fails for a passing reason (here the port is taken, after
// logon it's a leftover TUN adapter) is retried until it works.
func TestRetryAfterFailedStart(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:65083")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{DataDir: t.TempDir(), Binary: bin, DisableTUN: true, MixedPort: 65083, ClashPort: 65099, PingPort: 65098})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic")); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(); err == nil {
		t.Fatal("started on a taken port")
	}
	if st := s.Status(); !st.Reconnecting {
		t.Fatalf("no retry after a failed start: %+v", st)
	}
	busy.Close()
	deadline := time.Now().Add(20 * time.Second)
	for s.Status().State != core.StateRunning && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if st := s.Status(); st.State != core.StateRunning || st.Reconnecting {
		t.Fatalf("not back: %+v", st)
	}
}

// A chain through two local proxies (sing-box mixed inbounds): a request to
// the internet goes Hermes -> entry -> exit -> site, seen in their logs.
func TestChainTraffic(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	dir := t.TempDir()
	relay := func(name string, port int) string {
		logPath := filepath.Join(dir, name+".log")
		cfg := fmt.Sprintf(`{"log":{"level":"info","output":%q},
			"dns":{"servers":[{"type":"udp","tag":"d","server":"1.1.1.1"}]},
			"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":%d}],
			"outbounds":[{"type":"direct","tag":"out"}],
			"route":{"default_domain_resolver":"d"}}`, logPath, port)
		cfgPath := filepath.Join(dir, name+".json")
		os.WriteFile(cfgPath, []byte(cfg), 0o600)
		cmd := exec.Command(bin, "run", "-c", cfgPath)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		return logPath
	}
	entryLog, exitLog := relay("entry", 65071), relay("exit", 65072)
	time.Sleep(time.Second)

	s, err := New(Options{DataDir: dir, Binary: bin, DisableTUN: true, MixedPort: 65073, ClashPort: 65074, PingPort: 65075})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	r, err := s.ImportSubscription(`{"outbounds":[
		{"type":"socks","tag":"Entry","server":"127.0.0.1","server_port":65071},
		{"type":"socks","tag":"Exit","server":"127.0.0.1","server_port":65072}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain([]NodeRef{{r.SubID, "Entry"}, {r.SubID, "Exit"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(chainsID, "Entry → Exit"); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(); err != nil {
		t.Fatal(err)
	}

	proxy, _ := url.Parse(s.Status().SocksURL)
	hc := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	resp, err := hc.Get("http://cp.cloudflare.com/generate_204")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	time.Sleep(500 * time.Millisecond)
	entry, _ := os.ReadFile(entryLog)
	exit, _ := os.ReadFile(exitLog)
	// the request is on port 80; the "auto" group tests each server on 443
	if resp.StatusCode != 204 || !strings.Contains(string(entry), "connection to 127.0.0.1:65072") ||
		!strings.Contains(string(exit), "connection to cp.cloudflare.com:80") ||
		strings.Contains(string(entry), "connection to cp.cloudflare.com:80") {
		t.Fatalf("status %d\nentry log:\n%s\nexit log:\n%s", resp.StatusCode, entry, exit)
	}
}

// WireGuard as a chain's exit: the endpoint gets the detour, sing-box
// accepts the config.
func TestChainToWireGuardChecks(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	s := newService(t, t.TempDir())
	s.opts.Binary = bin
	if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic") + "\n" +
		"wireguard://AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=@engage.cloudflareclient.com:2408" +
		"?publickey=AgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4fICE=&address=172.16.0.2/32#WARP"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddChain([]NodeRef{{manualID, "Germany"}, {manualID, "WARP"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(chainsID, "Germany → WARP"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	cfg, _, _, _, err := s.buildLocked()
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), `"detour": "Germany"`) || !strings.Contains(string(cfg), `"endpoints"`) {
		t.Fatalf("%s", cfg)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	os.WriteFile(path, cfg, 0o600)
	if err := core.Check(t.Context(), bin, path, dir); err != nil {
		t.Fatal(err)
	}
}
