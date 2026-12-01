//go:build !windows

package core

import (
	"os/exec"
	"syscall"
)

// The client targets Windows; these keep the package buildable elsewhere.

func hideWindow(*exec.Cmd) {}

func prepareCore(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func interrupt(pid int) error { return syscall.Kill(pid, syscall.SIGINT) }

func isFileLocked(error) bool { return false }

type killOnClose struct{}

func newKillOnClose() (*killOnClose, error) { return &killOnClose{}, nil }
func (*killOnClose) assign(int) error       { return nil }
