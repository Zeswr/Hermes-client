//go:build !windows

package killswitch

import "errors"

var errUnsupported = errors.New("kill switch is supported on Windows only")

func Enable(Config) error    { return errUnsupported }
func Disable() error         { return nil }
func Enabled() (bool, error) { return false, nil }
