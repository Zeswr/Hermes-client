package app

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hermes/internal/i18n"
	"hermes/internal/update"
	"hermes/internal/version"
)

// Hermes looks for a newer release on GitHub at start and twice a day; the
// user installs it with one click: the zip is downloaded and checked, its
// files replace the running ones (renamed aside, as Windows lets a running
// exe be renamed but not overwritten), and the new hermes.exe starts.

const updateEvery = 12 * time.Hour

type updState struct {
	checking    bool
	rel         *update.Release // newer than this version; nil if none
	checked     time.Time
	err         string // the last manual check's or download's
	downloading bool
	progress    int
}

// UpdateView: what the window shows about updates.
type UpdateView struct {
	Checking    bool   `json:"checking"`
	Available   string `json:"available,omitempty"` // the newer version
	Page        string `json:"page,omitempty"`      // its release notes
	Checked     bool   `json:"checked"`             // a check has finished
	Downloading bool   `json:"downloading"`
	Progress    int    `json:"progress"`
	Error       string `json:"error,omitempty"`
}

func (u *updState) view() UpdateView {
	v := UpdateView{Checking: u.checking, Checked: !u.checked.IsZero(), Downloading: u.downloading,
		Progress: u.progress, Error: u.err}
	if u.rel != nil {
		v.Available, v.Page = u.rel.Version, u.rel.Page
	}
	return v
}

func (s *Service) updateChecks() {
	time.Sleep(20 * time.Second) // the connection comes first
	for {
		_ = s.CheckUpdate()
		time.Sleep(updateEvery)
	}
}

// CheckUpdate asks GitHub for the latest release.
func (s *Service) CheckUpdate() error {
	s.mu.Lock()
	if s.upd.checking || s.upd.downloading {
		s.mu.Unlock()
		return nil
	}
	s.upd.checking, s.upd.err = true, ""
	s.mu.Unlock()
	s.emitStatus()

	rel, err := update.Latest(context.Background())
	s.mu.Lock()
	s.upd.checking = false
	if err != nil {
		s.upd.err = err.Error()
	} else {
		s.upd.checked = time.Now()
		s.upd.rel = nil
		if update.Newer(rel.Version, version.Version) && rel.Asset(update.AssetWindows(rel.Version)) != nil {
			s.upd.rel = rel
		}
	}
	s.mu.Unlock()
	s.emitStatus()
	return err
}

func updateDir(dataDir string) string { return filepath.Join(dataDir, "update") }

// DownloadUpdate fetches the newer release's zip and unpacks it; the folder
// it returns goes to ApplyUpdate.
func (s *Service) DownloadUpdate() (string, error) {
	if exe, err := os.Executable(); err != nil || !strings.EqualFold(filepath.Base(exe), "hermes.exe") {
		// hermes-dev.exe and tests: the release's files are not theirs
		return "", errors.New(i18n.T("updates install only into hermes.exe", "обновление ставится только в hermes.exe"))
	}
	s.mu.Lock()
	rel := s.upd.rel
	if rel == nil || s.upd.downloading {
		s.mu.Unlock()
		return "", errors.New(i18n.T("no update to install", "нет обновления для установки"))
	}
	s.upd.downloading, s.upd.progress, s.upd.err = true, 0, ""
	s.mu.Unlock()
	s.emitStatus()

	dir, err := s.download(rel)
	s.mu.Lock()
	s.upd.downloading = false
	if err != nil {
		s.upd.err = err.Error()
	}
	s.mu.Unlock()
	s.emitStatus()
	return dir, err
}

func (s *Service) download(rel *update.Release) (string, error) {
	root := updateDir(s.opts.DataDir)
	_ = os.RemoveAll(root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	a := rel.Asset(update.AssetWindows(rel.Version))
	zipPath := filepath.Join(root, a.Name)
	last := time.Time{}
	err := update.Download(context.Background(), a, zipPath, func(p int) {
		s.mu.Lock()
		s.upd.progress = p
		s.mu.Unlock()
		if time.Since(last) > 300*time.Millisecond || p == 100 {
			last = time.Now()
			s.emitStatus()
		}
	})
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, rel.Version)
	if err := unzipFlat(zipPath, dir); err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(dir, "hermes.exe")); err != nil {
		return "", errors.New(i18n.T("the update has no hermes.exe", "в обновлении нет hermes.exe"))
	}
	return dir, nil
}

// unzipFlat unpacks the files at the zip's top level (the release zip has
// no folders); anything else is refused.
func unzipFlat(zipPath, dir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range r.File {
		name := f.Name
		if f.FileInfo().IsDir() || name != filepath.Base(name) || strings.ContainsAny(name, `\/:`) || name == ".." {
			return fmt.Errorf("unexpected entry in the update: %q", name)
		}
		if err := extract(f, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func extract(f *zip.File, path string) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

// ApplyUpdate puts the files of dir (from DownloadUpdate) in place of the
// running ones and starts the new hermes.exe, which waits for this process
// to end and reconnects if Hermes was connected. On failure everything is
// put back. The core must be stopped first (Shutdown).
func ApplyUpdate(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := swapFiles(filepath.Dir(exe), dir); err != nil {
		return err
	}
	return Restart(exe)
}

// swapFiles moves every file of dir into home; a file there already is
// renamed to <name>.old first. Any failure puts everything back.
func swapFiles(home, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var moved []string
	undo := func() {
		for i := len(moved) - 1; i >= 0; i-- {
			p := filepath.Join(home, moved[i])
			_ = os.Rename(p, filepath.Join(dir, moved[i]))
			_ = os.Rename(p+".old", p)
		}
	}
	for _, e := range entries {
		name := e.Name()
		p := filepath.Join(home, name)
		_ = os.Remove(p + ".old")
		if err := os.Rename(p, p+".old"); err != nil && !os.IsNotExist(err) {
			undo()
			return err
		}
		moved = append(moved, name)
		if err := os.Rename(filepath.Join(dir, name), p); err != nil {
			undo()
			return err
		}
	}
	return nil
}

// Restart starts exe as the Hermes that follows this one.
func Restart(exe string) error {
	cmd := exec.Command(exe, "--updated", "--wait-pid="+strconv.Itoa(os.Getpid()))
	cmd.Dir = filepath.Dir(exe)
	return cmd.Start()
}

// CleanUpdate removes what an update left: the old files renamed aside and
// the downloaded zip. Run at start; a file still held stays until later.
func CleanUpdate(home, dataDir string) {
	old, _ := filepath.Glob(filepath.Join(home, "*.old"))
	for _, p := range old {
		_ = os.Remove(p)
	}
	_ = os.RemoveAll(updateDir(dataDir))
}
