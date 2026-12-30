//go:build integration

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hermes/internal/core"
)

// Broken servers of a JSON subscription don't keep the good one from
// connecting; picked, they say what is wrong with them.
func TestBrokenServersLeftOut(t *testing.T) {
	bin := os.Getenv("HERMES_SINGBOX")
	if bin == "" {
		bin, _ = filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("sing-box not found at %s", bin)
	}
	s, err := New(Options{DataDir: t.TempDir(), Binary: bin, DisableTUN: true, MixedPort: 65076, ClashPort: 65077, PingPort: 65078})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	const ss = `"type":"shadowsocks","server":"192.0.2.1","server_port":1,"password":"x","method":`
	r, err := s.ImportSubscription(`{"outbounds":[
		{"tag":"Field",` + ss + `"aes-128-gcm","foo":1},
		{"tag":"Good",` + ss + `"aes-128-gcm"},
		{"tag":"Method",` + ss + `"nope"},
		{"tag":"Type",` + ss + `5},
		{"tag":"Detour",` + ss + `"aes-128-gcm","detour":"nowhere"},
		{"tag":"Circle",` + ss + `"aes-128-gcm","detour":"proxy-out"},
		{"tag":"NoTLS","type":"hysteria2","server":"192.0.2.1","server_port":1,"password":"x"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, pick := range []string{"Good", AutoNode} {
		if err := s.SelectNode(r.SubID, pick); err != nil {
			t.Fatal(err)
		}
		if err := s.Connect(); err != nil {
			t.Fatalf("%s: %v", pick, err)
		}
		if st := s.Status(); st.State != core.StateRunning || st.Error != nil {
			t.Fatalf("%s: %s %+v", pick, st.State, st.Error)
		}
		for _, n := range s.Status().Subs[0].Nodes {
			if (n.Refused == "") != (n.Tag == "Good") {
				t.Errorf("%s: refused %q", n.Tag, n.Refused)
			}
		}
	}
	if err := s.SelectNode(r.SubID, "Method"); err == nil || !strings.Contains(err.Error(), "unknown method") {
		t.Errorf("picked a broken one: %v", err)
	}
	if st := s.Status(); st.Selected != AutoNode || st.State != core.StateRunning {
		t.Errorf("after that: %s %s", st.Selected, st.State)
	}
	if err := s.Disconnect(); err != nil {
		t.Fatal(err)
	}
	// picked before it was known
	r, err = s.ImportSubscription(`{"outbounds":[{"tag":"Bad",` + ss + `"nope2"},{"tag":"Fine",` + ss + `"aes-128-gcm"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(r.SubID, "Bad"); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(); err == nil || !strings.Contains(err.Error(), `"Bad"`) {
		t.Errorf("connected to a broken one: %v", err)
	} else {
		t.Log(err)
	}
}
