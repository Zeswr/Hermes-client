package gui

import (
	"image/color"
	"sync"

	"hermes/internal/icon"
)

// Icons: the mark of internal/icon on the dark tile, tinted by the
// connection state (the tray).

var (
	colorOff     = color.NRGBA{0x8a, 0x87, 0x82, 0xff}
	colorBusy    = color.NRGBA{0x8a, 0x55, 0x12, 0xff}
	colorOn      = icon.Orange
	colorFailed  = color.NRGBA{0xe5, 0x60, 0x4d, 0xff}
	iconCache    = map[iconKey][]byte{}
	iconCacheMux sync.Mutex
)

type iconKey struct {
	c    color.NRGBA
	size int
}

// Icon returns a PNG of the given size, the mark in the given colour.
func Icon(c color.NRGBA, size int) []byte {
	iconCacheMux.Lock()
	defer iconCacheMux.Unlock()
	k := iconKey{c, size}
	if b, ok := iconCache[k]; ok {
		return b
	}
	st := icon.App
	st.Mark = c
	iconCache[k] = icon.PNG(st, size)
	return iconCache[k]
}

// AppIcon is the application icon (exe, window).
func AppIcon(size int) []byte { return Icon(colorOn, size) }
