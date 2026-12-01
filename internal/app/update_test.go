package app

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func TestSwapFiles(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "hermes.exe"), "old hermes")
	write(t, filepath.Join(home, "sing-box.exe"), "old core")
	write(t, filepath.Join(dir, "hermes.exe"), "new hermes")
	write(t, filepath.Join(dir, "sing-box.exe"), "new core")
	write(t, filepath.Join(dir, "README.txt"), "new readme")
	if err := swapFiles(home, dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"hermes.exe": "new hermes", "sing-box.exe": "new core",
		"README.txt": "new readme", "hermes.exe.old": "old hermes", "sing-box.exe.old": "old core"} {
		if got := read(t, filepath.Join(home, name)); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	CleanUpdate(home, t.TempDir())
	if _, err := os.Stat(filepath.Join(home, "hermes.exe.old")); !os.IsNotExist(err) {
		t.Error("old files stay")
	}
}

func TestSwapFilesUndo(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "a.exe"), "old a")
	write(t, filepath.Join(dir, "a.exe"), "new a")
	// b.exe can't be placed: a folder of that name is in the way
	if err := os.Mkdir(filepath.Join(home, "b.exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, "b.exe", "x"), "")
	write(t, filepath.Join(dir, "b.exe"), "new b")
	if err := os.Mkdir(filepath.Join(home, "b.exe.old"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, "b.exe.old", "y"), "") // a non-empty folder: the rename aside fails
	if err := swapFiles(home, dir); err == nil {
		t.Fatal("no error")
	}
	if got := read(t, filepath.Join(home, "a.exe")); got != "old a" {
		t.Errorf("a.exe not put back: %q", got)
	}
}

func TestUnzipFlat(t *testing.T) {
	dir := t.TempDir()
	mk := func(names ...string) string {
		p := filepath.Join(dir, "u.zip")
		f, _ := os.Create(p)
		w := zip.NewWriter(f)
		for _, n := range names {
			e, _ := w.Create(n)
			_, _ = e.Write([]byte(n))
		}
		_ = w.Close()
		_ = f.Close()
		return p
	}
	if err := unzipFlat(mk("hermes.exe", "README.txt"), filepath.Join(dir, "ok")); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dir, "ok", "hermes.exe")) != "hermes.exe" {
		t.Error("content")
	}
	for _, bad := range []string{"../evil.exe", "sub/x.exe", `..\evil.exe`} {
		if err := unzipFlat(mk(bad), filepath.Join(dir, "bad")); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
