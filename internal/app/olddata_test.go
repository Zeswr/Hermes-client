package app

import (
	"os"
	"path/filepath"
	"testing"
)

// The servers and lists of %APPDATA%\Hermes are copied next to the exe once.
func TestAdoptOldData(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("AppData", cfg)
	old := filepath.Join(cfg, "Hermes")
	_ = os.MkdirAll(filepath.Join(old, "rules"), 0o700)
	_ = os.WriteFile(filepath.Join(old, "state.dat"), []byte("old"), 0o600)
	_ = os.WriteFile(filepath.Join(old, "rules", "geoip-ru.srs"), []byte("srs"), 0o600)

	dir := filepath.Join(t.TempDir(), "data")
	if err := AdoptOldData(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "state.dat")); string(b) != "old" {
		t.Fatalf("state.dat %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "rules", "geoip-ru.srs")); string(b) != "srs" {
		t.Fatalf("rules %q", b)
	}
	// once: what Hermes saved here since is kept
	_ = os.WriteFile(filepath.Join(dir, "state.dat"), []byte("new"), 0o600)
	if err := AdoptOldData(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "state.dat")); string(b) != "new" {
		t.Fatalf("copied again: %q", b)
	}
	if _, err := os.Stat(filepath.Join(old, "state.dat")); err != nil {
		t.Fatal("the old one was touched")
	}
}
