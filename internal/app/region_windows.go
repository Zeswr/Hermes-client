package app

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"

	"hermes/internal/i18n"
)

// Windows 10 1709 and later.
var (
	procGetGeo = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultGeoName")
	procSetGeo = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetUserGeoName")
)

func errOldWindows() error {
	return errors.New(i18n.T("this Windows can't change the country (it needs Windows 10 1709 or later)",
		"эта Windows не умеет менять страну (нужна Windows 10 1709 или новее)"))
}

// windowsRegion is the user's country in Windows' settings, "DE".
func windowsRegion() (string, error) {
	if procGetGeo.Find() != nil {
		return "", errOldWindows()
	}
	buf := make([]uint16, 16)
	n, _, err := procGetGeo.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return "", i18n.E("could not read the country: %w", "не удалось узнать страну: %w", err)
	}
	return windows.UTF16ToString(buf), nil
}

func setWindowsRegion(country string) error {
	if procSetGeo.Find() != nil {
		return errOldWindows()
	}
	p, err := windows.UTF16PtrFromString(country)
	if err != nil {
		return err
	}
	if ok, _, err := procSetGeo.Call(uintptr(unsafe.Pointer(p))); ok == 0 {
		return i18n.E("could not set the country %s: %w", "не удалось поставить страну %s: %w", country, err)
	}
	return nil
}
