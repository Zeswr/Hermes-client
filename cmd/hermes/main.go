// Command hermes is the release client. Its manifest (rsrc_windows_amd64.syso,
// built by build.ps1) requires administrator rights: TUN needs them.
package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"hermes/internal/app"
	"hermes/internal/gui"
	"hermes/internal/killswitch"
	"hermes/internal/version"

	"golang.org/x/sys/windows"
)

func main() {
	// Emergency exit from the kill switch when Hermes itself can't start:
	// hermes.exe --unblock removes the rules and quits.
	if slices.Contains(os.Args[1:], "--unblock") {
		if err := killswitch.Disable(); err != nil {
			fatal(err)
		}
		gui.InfoBox("Hermes", "Kill switch removed: the internet is unblocked.\nKill switch снят: интернет разблокирован.")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		fatal(err)
	}
	// everything Hermes keeps lives next to it and its cores: the servers
	// (state.dat), the lists, the cores' work files, the window's data
	dataDir := filepath.Join(filepath.Dir(exe), "data")
	app.OpenLog(dataDir)
	app.Logf("start: Hermes %s, %s, args %q", version.Version, exe, os.Args[1:])
	// started by an update: the Hermes before it is still quitting and holds
	// the single-instance lock
	waitForPID(os.Args[1:])
	app.CleanUpdate(filepath.Dir(exe), dataDir)
	if err := app.AdoptOldData(dataDir); err != nil {
		fatal(err)
	}
	err = gui.Run(gui.Options{
		App: app.Options{
			DataDir:         dataDir,
			Binary:          filepath.Join(filepath.Dir(exe), "sing-box.exe"),
			KillSwitch:      true,
			ManageAutostart: true,
			DebugLog:        debugLog(),
		},
		Autostart:  slices.Contains(os.Args[1:], "--autostart"),
		Reconnect:  slices.Contains(os.Args[1:], "--updated"),
		InstanceID: "hermes.client",
		Title:      "Hermes",
	})
	if err != nil {
		fatal(err)
	}
}

// debugLog: started with --debug-log, the core writes a detailed log to
// hermes-debug.log on the desktop (for support; it grows fast).
func debugLog() string {
	if !slices.Contains(os.Args[1:], "--debug-log") {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Desktop", "hermes-debug.log")
}

// waitForPID waits (up to 30 s) for the process of --wait-pid=N to end.
func waitForPID(args []string) {
	for _, a := range args {
		v, ok := strings.CutPrefix(a, "--wait-pid=")
		if !ok {
			continue
		}
		pid, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return
		}
		h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			return // already gone
		}
		_, _ = windows.WaitForSingleObject(h, 30000)
		_ = windows.CloseHandle(h)
	}
}

func fatal(err error) {
	gui.ErrorBox("Hermes", err.Error())
	os.Exit(1)
}
