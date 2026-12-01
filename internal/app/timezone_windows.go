package app

import (
	"errors"
	"os/exec"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"hermes/internal/core"
	"hermes/internal/i18n"
)

// icu.dll ships with Windows 10 1903 and later.
var ucalGetWindowsTimeZoneID = windows.NewLazySystemDLL("icu.dll").NewProc("ucal_getWindowsTimeZoneID")

// windowsZone maps an IANA zone ("Europe/Berlin") to Windows' name for it
// ("W. Europe Standard Time").
func windowsZone(iana string) (string, error) {
	if err := ucalGetWindowsTimeZoneID.Find(); err != nil {
		return "", errors.New(i18n.T("this Windows can't map time zones (it needs Windows 10 1903 or later)",
			"эта Windows не умеет сопоставлять пояса (нужна Windows 10 1903 или новее)"))
	}
	id, err := windows.UTF16FromString(iana)
	if err != nil {
		return "", err
	}
	out := make([]uint16, 128)
	var status int32
	n, _, _ := ucalGetWindowsTimeZoneID.Call(uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)-1),
		uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), uintptr(unsafe.Pointer(&status)))
	if status > 0 || int32(n) <= 0 {
		return "", i18n.E("no Windows time zone for %s", "для %s нет часового пояса Windows", iana)
	}
	return windows.UTF16ToString(out[:n]), nil
}

func currentZone() (string, error) {
	cmd := exec.Command("tzutil", "/g")
	core.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", i18n.E("could not read the time zone: %w", "не удалось узнать часовой пояс: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func setZone(win string) error {
	cmd := exec.Command("tzutil", "/s", win)
	core.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return i18n.E("could not set the time zone %q: %v %s", "не удалось поставить часовой пояс %q: %v %s", win, err, strings.TrimSpace(string(out)))
	}
	return nil
}
