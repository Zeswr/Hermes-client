package app

import (
	"encoding/json"
	"testing"
)

// The adapter's name stays after a clean stop and changes after any other
// end of the core, also when Hermes was closed in between.
func TestTunNameAfterUncleanStop(t *testing.T) {
	dir := t.TempDir()
	start := func(clean bool) string {
		t.Helper()
		s := newService(t, dir)
		s.opts.DisableTUN = false
		if len(s.p.Subs) == 0 {
			if _, err := s.ImportSubscription(fixtureLinks(t, "hy2_basic")); err != nil {
				t.Fatal(err)
			}
		}
		if clean { // what stopCore keeps
			s.p.TunLeft = false
		}
		_ = s.Connect() // the test's core can't start: the name is kept anyway
		s.cancelRetry()
		s = newService(t, dir)
		s.opts.DisableTUN = false
		s.mu.Lock()
		cfg, _, _, _, err := s.buildLocked()
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Inbounds []struct {
				Type string `json:"type"`
				Name string `json:"interface_name"`
			} `json:"inbounds"`
		}
		if err := json.Unmarshal(cfg, &c); err != nil {
			t.Fatal(err)
		}
		for _, in := range c.Inbounds {
			if in.Type == "tun" {
				return in.Name
			}
		}
		t.Fatal("no TUN in the config")
		return ""
	}
	for i, x := range []struct {
		clean bool
		want  string
	}{{false, "hermes0"}, {true, "hermes0"}, {false, "hermes1"}, {false, "hermes2"}, {true, "hermes2"}} {
		if got := start(x.clean); got != x.want {
			t.Errorf("start %d (clean %v): %s, want %s", i, x.clean, got, x.want)
		}
	}
}
