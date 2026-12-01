//go:build !windows

package app

// The client targets Windows; elsewhere state is stored as is.
func protect(data []byte) ([]byte, error)   { return data, nil }
func unprotect(data []byte) ([]byte, error) { return data, nil }
