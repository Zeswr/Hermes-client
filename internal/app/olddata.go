package app

import (
	"os"
	"path/filepath"
)

// AdoptOldData copies what earlier versions kept in %APPDATA%\Hermes into
// dir, once: when dir has no state.dat yet. The old folder stays as it was.
func AdoptOldData(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "state.dat")); err == nil {
		return nil
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return nil
	}
	old := filepath.Join(cfg, "Hermes")
	if _, err := os.Stat(filepath.Join(old, "state.dat")); err != nil {
		return nil // a new installation
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// the lists first: state.dat last, so a copy cut short is redone
	_ = os.CopyFS(filepath.Join(dir, "rules"), os.DirFS(filepath.Join(old, "rules")))
	data, err := os.ReadFile(filepath.Join(old, "state.dat"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "state.dat"), data, 0o600)
}
