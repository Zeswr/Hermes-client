package app

import "testing"

func TestRegionFollowsServer(t *testing.T) {
	win := "RU"
	oldGet, oldSet := currentRegion, writeRegion
	currentRegion = func() (string, error) { return win, nil }
	writeRegion = func(c string) error { win = c; return nil }
	defer func() { currentRegion, writeRegion = oldGet, oldSet }()

	dir := t.TempDir()
	s := newService(t, dir)
	set := func(c, want string) {
		t.Helper()
		if err := s.setRegion(c); err != nil {
			t.Fatal(err)
		}
		if win != want {
			t.Fatalf("Windows has %s, want %s", win, want)
		}
	}
	restore := func(want string) {
		t.Helper()
		if err := s.restoreRegion(); err != nil {
			t.Fatal(err)
		}
		if win != want || s.p.RegionSet != "" || s.p.RegionRestore != "" {
			t.Fatalf("Windows has %s, want %s (%q %q)", win, want, s.p.RegionSet, s.p.RegionRestore)
		}
	}
	restore("RU") // never changed
	set("DE", "DE")
	set("NL", "NL")        // another server
	s = newService(t, dir) // Hermes crashed
	restore("RU")

	set("DE", "DE")
	win = "FR" // the user picked another one meanwhile
	restore("FR")
	win = "RU"
	set("DE", "DE")
	win = "FR"
	set("NL", "NL")
	restore("FR")

	win = "DE"
	set("DE", "DE") // a server at home
	restore("DE")
	set("NL", "NL")
	set("DE", "DE") // back at home
	restore("DE")
	for _, c := range []string{"", "de", "Germany"} {
		if s.setRegion(c) == nil || win != "DE" {
			t.Errorf("country %q taken", c)
		}
	}
}
