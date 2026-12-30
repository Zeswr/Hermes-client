//go:build !windows

package app

import "errors"

func windowsRegion() (string, error) { return "", errors.New("the country is set on Windows only") }
func setWindowsRegion(string) error  { return errors.New("the country is set on Windows only") }
