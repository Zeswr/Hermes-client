//go:build integration

package app

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hermes/internal/core"
)

// Servers a refresh brought are measured by a core of their own: the
// connection in use stays. Needs the internet (Cloudflare's test page).
func TestPingNewServersApart(t *testing.T) {
	bin, _ := filepath.Abs(filepath.Join("..", "..", "bin", "sing-box.exe"))
	if _, err := os.Stat(bin); err != nil {
		t.Skip(err)
	}
	old := pingInterface
	pingInterface = func([]net.IP) string { return "" }
	defer func() { pingInterface = old }()
	srv, err := core.StartSidecar(t.Context(), bin, []string{"run", "-c", "stdin"}, []byte(`{"log":{"level":"error"},"inbounds":[
		{"type":"shadowsocks","listen":"127.0.0.1","listen_port":65095,"method":"aes-128-gcm","password":"a"},
		{"type":"shadowsocks","listen":"127.0.0.1","listen_port":65096,"method":"aes-128-gcm","password":"b"}],
		"outbounds":[{"type":"direct"}]}`), t.TempDir(), func(l string) { t.Log(l) },
		[]string{"127.0.0.1:65095", "127.0.0.1:65096"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	s, err := New(Options{DataDir: t.TempDir(), Binary: bin, DisableTUN: true, MixedPort: 65091, ClashPort: 65092, PingPort: 65093})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	s.Startup(false)
	const ss = `{"type":"shadowsocks","server":"127.0.0.1","method":"aes-128-gcm",`
	r, err := s.ImportSubscription(`{"outbounds":[` + ss + `"tag":"Use","server_port":65095,"password":"a"},` + ss + `"tag":"Old name","server_port":65096,"password":"b"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(r.SubID, "Use"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	for i := range s.p.Profiles { // no rule lists to download: that reconnects
		s.p.Profiles[i].Rules = nil
	}
	s.mu.Unlock()
	if err := s.Connect(); err != nil {
		t.Fatal(err)
	}
	// what a refresh does: one renamed, new ones, one of them broken
	fresh := `{"outbounds":[` + strings.Join([]string{
		ss + `"tag":"Broken","server_port":65096,"password":"b","nope":1}`,
		ss + `"tag":"Use","server_port":65095,"password":"a"}`,
		ss + `"tag":"New name","server_port":65096,"password":"b"}`,
		ss + `"tag":"New","server_port":65096,"password":"b","udp_over_tcp":true}`,
		ss + `"tag":"Dead","server_port":1,"password":"b"}`}, ",") + `]}`
	res, err := s.ImportSubscription(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SelectNode(r.SubID, "Use"); err != nil {
		t.Fatal(err)
	}
	pid := s.mgr.PID()
	s.mu.Lock()
	for i := range s.p.Subs { // the same subscription, as a refresh leaves it
		if s.p.Subs[i].ID == r.SubID {
			for _, x := range s.p.Subs {
				if x.ID == res.SubID {
					s.p.Subs[i].Result = x.Result
				}
			}
		}
	}
	s.mu.Unlock()
	d, err := s.PingNodes()
	if err != nil {
		t.Fatal(err)
	}
	for tag, works := range map[string]bool{"Use": true, "New name": true, "New": true, "Dead": false, "Broken": false} {
		if got := d[nodeKey(r.SubID, tag)]; (got > 0) != works {
			t.Errorf("%s: %d ms", tag, got)
		}
	}
	if s.mgr.PID() != pid || s.Status().Selected != "Use" {
		t.Errorf("the connection was restarted: pid %d→%d, selected %q", pid, s.mgr.PID(), s.Status().Selected)
	}
	t.Log(d)
	for _, l := range LogLines() {
		if strings.Contains(l, "ping") {
			t.Log(l)
		}
	}
}
