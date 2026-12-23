//go:build integration

package core

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Integration tests run the real core. They never use TUN: the user's live
// sing-box with TUN carries all traffic on this machine. Only a mixed inbound
// on a high loopback port is allowed.
const (
	testMixedAddr = "127.0.0.1:65080"
	testClashAddr = "127.0.0.1:65091"
)

func binaryPath(t *testing.T) string {
	t.Helper()
	p := os.Getenv("HERMES_SINGBOX")
	if p == "" {
		p, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("sing-box not found at %s (set HERMES_SINGBOX)", p)
	}
	return p
}

func requireFreePort(t *testing.T, addr string) {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("%s is busy, skipping: %v", addr, err)
	}
	l.Close()
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	bin := binaryPath(t)
	requireFreePort(t, testMixedAddr)
	requireFreePort(t, testClashAddr)
	m, err := NewManager(Options{
		Binary:       bin,
		WorkDir:      t.TempDir(),
		ReadyTimeout: 15 * time.Second,
		OnLog:        func(l string) { t.Log("core: " + l) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	return m
}

func start(t *testing.T, m *Manager, config string) error {
	t.Helper()
	if strings.Contains(config, `"tun"`) {
		t.Fatal("TUN inbound is forbidden in tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return m.Start(ctx, []byte(config))
}

// DNS is explicit udp: a "local" resolver in a second core hangs while the
// user's TUN instance is running.
const mixedConfig = `{
  "log": {"level": "info"},
  "dns": {"servers": [{"type": "udp", "tag": "dns-test", "server": "1.1.1.1"}]},
  "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 65080}],
  "outbounds": [{"type": "direct", "tag": "direct"}],
  "route": {"final": "direct", "default_domain_resolver": "dns-test"},
  "experimental": {"clash_api": {"external_controller": "127.0.0.1:65091", "secret": "test"}}
}`

func TestProbeBinary(t *testing.T) {
	b, err := ProbeBinary(context.Background(), binaryPath(t), PinnedSHA256)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("sing-box %s", b.Version)
}

func TestStartCurlStop(t *testing.T) {
	m := newTestManager(t)
	t.Logf("test process has console: %v", hasConsole())

	if err := start(t, m, mixedConfig); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if s, _ := m.State(); s != StateRunning {
		t.Fatalf("state = %s", s)
	}

	// socks5: curl resolves (IPv4 only, IPv6 is blocked here); socks5h: the core resolves.
	for _, proxy := range []string{"socks5://", "socks5h://"} {
		out, err := exec.Command("curl.exe", "-4", "-s", "-o", "NUL", "-w", "%{http_code}", "--max-time", "10",
			"-x", proxy+testMixedAddr, "http://cp.cloudflare.com/generate_204").Output()
		if err != nil {
			t.Fatalf("curl %s: %v", proxy, err)
		}
		if string(out) != "204" {
			t.Fatalf("curl %s via core: HTTP %s, want 204", proxy, out)
		}
	}

	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if s, err := m.State(); s != StateStopped || err != nil {
		t.Fatalf("after Stop: %s %v", s, err)
	}
	if m.LastStopForced() {
		t.Error("core was killed instead of a graceful stop")
	}
	requireFreeAfterStop(t, testMixedAddr)
}

// The GUI build has no console, so Stop goes through AttachConsole to the
// core's own hidden console. Re-run the start/stop test in a detached copy
// of the test binary to cover that path.
func TestStartCurlStopWithoutConsole(t *testing.T) {
	if os.Getenv("HERMES_DETACHED_CHILD") == "1" {
		if hasConsole() {
			t.Fatal("child still has a console")
		}
		TestStartCurlStop(t)
		return
	}
	binaryPath(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartCurlStopWithoutConsole$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), "HERMES_DETACHED_CHILD=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008} // DETACHED_PROCESS
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), "--- SKIP") {
		t.Skipf("detached run skipped:\n%s", out)
	}
	if err != nil || !strings.Contains(string(out), "--- PASS: TestStartCurlStopWithoutConsole") {
		t.Fatalf("detached run failed: %v\n%s", err, out)
	}
}

func requireFreeAfterStop(t *testing.T, addr string) {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("%s still busy after Stop: %v", addr, err)
	}
	l.Close()
}

func TestCheckRejects(t *testing.T) {
	m := newTestManager(t)
	cfg := strings.Replace(mixedConfig, `"route": {"final": "direct",`,
		`"route": {"rules": [{"outbond": "direct"}], "final": "direct",`, 1)
	err := start(t, m, cfg)
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want *ConfigError, got %v", err)
	}
	if ce.Stage != StageCheck || ce.Path != "route.rules[0].outbond" || ce.Hint == "" {
		t.Fatalf("got %+v", ce)
	}
	if s, _ := m.State(); s != StateFailed {
		t.Fatalf("state = %s", s)
	}
	t.Log(ce.Error())
}

func TestStartFailure(t *testing.T) {
	m := newTestManager(t)
	// passes `check`, fails when services start: an address of no interface
	// (a missing final tag fails `check` since 1.14.8)
	cfg := strings.Replace(mixedConfig, `"listen": "127.0.0.1"`, `"listen": "192.0.2.1"`, 1)
	err := start(t, m, cfg)
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want *ConfigError, got %v", err)
	}
	if ce.Stage != StageStart || !strings.Contains(ce.Message, "192.0.2.1") {
		t.Fatalf("got %+v", ce)
	}
	t.Log(ce.Error())
}

func TestPortBusy(t *testing.T) {
	m := newTestManager(t)
	l, err := net.Listen("tcp", testMixedAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	err = start(t, m, mixedConfig)
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want *ConfigError, got %v", err)
	}
	if ce.Hint != "порт уже занят другой программой" {
		t.Fatalf("got %+v", ce)
	}
	t.Log(ce.Error())
}

func TestCrashDetected(t *testing.T) {
	m := newTestManager(t)
	if err := start(t, m, mixedConfig); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	own := m.cmd.Process // the child this manager started, nothing else
	exited := m.exited
	m.mu.Unlock()
	if err := own.Kill(); err != nil {
		t.Fatal(err)
	}
	<-exited
	s, err := m.State()
	var ce *ConfigError
	if s != StateFailed || !errors.As(err, &ce) || ce.Stage != StageRun {
		t.Fatalf("state = %s, err = %v", s, err)
	}
	t.Log(err)
}

func TestSecondStartRejected(t *testing.T) {
	m := newTestManager(t)
	if err := start(t, m, mixedConfig); err != nil {
		t.Fatal(err)
	}
	if err := start(t, m, mixedConfig); err == nil {
		t.Fatal("second Start succeeded")
	}
}

// Kill (Windows shutting down) stops the core at once and frees its port.
func TestKill(t *testing.T) {
	m := newTestManager(t)
	if err := start(t, m, mixedConfig); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t0 := time.Now()
	if err := m.Kill(context.Background()); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("Kill took %v", d)
	}
	if s, _ := m.State(); s != StateStopped {
		t.Fatalf("after Kill: %s", s)
	}
	requireFreeAfterStop(t, testMixedAddr)
}
