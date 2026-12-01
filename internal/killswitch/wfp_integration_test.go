//go:build integration && windows

package killswitch

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Real WFP rules, run from an elevated terminal:
//
//	go test -tags integration -run WFP ./internal/killswitch/
//
// Blocking is scoped to TEST-NET-2 (198.51.100.0/24, never routed on the
// internet), so the machine and any running VPN keep working. A blocked
// connect fails at once with WSAEACCES; an allowed one just times out.
var scope = []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")}

func testConfig(t *testing.T) Config {
	core, _ := filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	if _, err := os.Stat(core); err != nil {
		t.Skipf("no %s", core)
	}
	// the core is an app WFP allows: it must not be this test binary
	return Config{CoreExe: core, Scope: scope, DirectNets: []netip.Prefix{netip.MustParsePrefix("198.51.100.7/32")}}
}

func blocked(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 1500*time.Millisecond)
	if err == nil {
		c.Close()
		return false
	}
	return errors.Is(err, windows.WSAEACCES)
}

func TestWFPKillSwitch(t *testing.T) {
	if os.Getenv("HERMES_KS_CHILD") == "1" {
		// the child installs the rules and exits: they must stay
		if err := Enable(testConfig(t)); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an elevated terminal")
	}
	cfg := testConfig(t)
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Disable() })

	if blocked("198.51.100.1:80") {
		t.Fatal("blocked before the kill switch is on")
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestWFPKillSwitch$", "-test.count=1")
	cmd.Env = append(os.Environ(), "HERMES_KS_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}

	if on, err := Enabled(); err != nil || !on {
		t.Fatalf("rules gone after the process that added them exited: %v %v", on, err)
	}
	if !blocked("198.51.100.1:80") {
		t.Fatal("not blocked while the kill switch is on")
	}
	if blocked("198.51.100.7:80") {
		t.Fatal("a direct-rule address is blocked")
	}

	// replacing the rules keeps blocking and does not pile rules up
	s, _ := session()
	before, _ := ourRules(s)
	s.Close()
	if err := Enable(cfg); err != nil {
		t.Fatal(err)
	}
	s, _ = session()
	after, _ := ourRules(s)
	s.Close()
	if len(after) != len(before) || !blocked("198.51.100.1:80") {
		t.Fatalf("replace: %d rules before, %d after", len(before), len(after))
	}

	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := Enabled(); on || blocked("198.51.100.1:80") {
		t.Fatal("still blocked after Disable")
	}
}
