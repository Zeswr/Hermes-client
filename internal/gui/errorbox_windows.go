package gui

import (
	"os/exec"

	"golang.org/x/sys/windows"
)

// openURL opens a link in the default browser. Hermes runs as administrator;
// a browser started from it directly (Wails' rundll32) may not appear, while
// explorer.exe hands the link to the user's own shell.
func openURL(url string) error {
	return exec.Command("explorer.exe", url).Start()
}

// ErrorBox shows a native error dialog; used when the app fails before its
// window exists.
func ErrorBox(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONERROR)
}

// InfoBox shows a native information dialog.
func InfoBox(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONINFORMATION)
}
