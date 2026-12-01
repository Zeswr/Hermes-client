package core

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procAttachConsole         = kernel32.NewProc("AttachConsole")
	procFreeConsole           = kernel32.NewProc("FreeConsole")
	procGenerateCtrlEvent     = kernel32.NewProc("GenerateConsoleCtrlEvent")
)

// consoleMu serialises the attach/free dance: a process has one console.
var consoleMu sync.Mutex

// hasConsole reports whether this process is attached to a console
// (true under `go test`/terminal, false for the GUI build).
func hasConsole() bool {
	var buf [1]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&buf[0])), 1)
	return n > 0
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// prepareCore puts sing-box into its own process group so CTRL_BREAK can be
// sent to it alone. With our own console the child shares it; without one
// (GUI) it gets a hidden console of its own.
func prepareCore(cmd *exec.Cmd) {
	flags := uint32(windows.CREATE_NEW_PROCESS_GROUP)
	if !hasConsole() {
		flags |= windows.CREATE_NO_WINDOW
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
}

// interrupt asks the process to shut down gracefully. Go maps CTRL_BREAK to
// os.Interrupt, which sing-box handles by closing all services.
// Only the process group of pid (our own child) is signalled.
func interrupt(pid int) error {
	consoleMu.Lock()
	defer consoleMu.Unlock()

	if hasConsole() {
		return ctrlBreak(pid)
	}
	if r, _, err := procAttachConsole.Call(uintptr(pid)); r == 0 {
		return fmt.Errorf("attach console: %w", err)
	}
	defer procFreeConsole.Call()
	return ctrlBreak(pid)
}

func ctrlBreak(pid int) error {
	if r, _, err := procGenerateCtrlEvent.Call(windows.CTRL_BREAK_EVENT, uintptr(pid)); r == 0 {
		return fmt.Errorf("GenerateConsoleCtrlEvent: %w", err)
	}
	return nil
}

func isFileLocked(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// killOnClose is a Job Object that terminates its processes when the last
// handle is closed, i.e. when the client exits or crashes.
type killOnClose struct{ h windows.Handle }

func newKillOnClose() (*killOnClose, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return &killOnClose{h: h}, nil
}

func (j *killOnClose) assign(pid int) error {
	ph, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ph)
	return windows.AssignProcessToJobObject(j.h, ph)
}
