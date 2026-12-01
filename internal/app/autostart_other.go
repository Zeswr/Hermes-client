//go:build !windows

package app

import "errors"

func setAutostart(string, bool) error {
	return errors.New("autostart is supported on Windows only")
}
func autostartEnabled() bool       { return false }
func autostartCurrent(string) bool { return true }
