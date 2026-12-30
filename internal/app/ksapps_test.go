package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A program of a direct rule installed later changes the kill switch's list.
func TestExistingApps(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.exe"), filepath.Join(dir, "b.exe")
	if err := os.WriteFile(a, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := existing([]string{a, b, dir}); !slices.Equal(got, []string{a}) {
		t.Fatalf("%q", got)
	}
	if err := os.WriteFile(b, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := existing([]string{a, b}); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("%q", got)
	}
}
