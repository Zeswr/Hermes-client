//go:build !windows

package app

import "errors"

var errNoTZ = errors.New("time zones are set on Windows only")

func windowsZone(string) (string, error) { return "", errNoTZ }
func currentZone() (string, error)       { return "", errNoTZ }
func setZone(string) error               { return errNoTZ }
