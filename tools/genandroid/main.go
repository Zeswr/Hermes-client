// genandroid writes the Android TV launcher images: an adaptive icon (the
// launcher cuts it to its own shape, a circle on Google TV, with no
// transparent corners to fill in white), a plain icon for older launchers
// and the 320x180 banner.
//
//	go run ./tools/genandroid android/common/res android/tv/res
package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"

	"hermes/internal/icon"
)

func main() {
	res, tvRes := os.Args[1], os.Args[2] // common images, the TV's banner
	if len(os.Args) > 3 { // another mark to try: a file with SVG path data
		d, err := os.ReadFile(os.Args[3])
		if err != nil {
			panic(err)
		}
		icon.SetPath(string(d))
	}
	write(filepath.Join(res, "mipmap-xhdpi", "ic_launcher.png"), icon.PNG(icon.App, 96))
	write(filepath.Join(res, "mipmap-xxxhdpi", "ic_launcher.png"), icon.PNG(icon.App, 192))

	// adaptive icon: 108dp canvas, the mark inside the 66dp safe zone
	fg := icon.Style{Mark: icon.Orange, Scale: 0.8 * 66 / 108}
	write(filepath.Join(res, "mipmap-xhdpi", "ic_launcher_foreground.png"), icon.PNG(fg, 216))
	write(filepath.Join(res, "mipmap-xxxhdpi", "ic_launcher_foreground.png"), icon.PNG(fg, 432))
	write(filepath.Join(res, "values", "icon.xml"), []byte(`<?xml version="1.0" encoding="utf-8"?>
<resources>
    <color name="icon_background">#0C0C0C</color>
</resources>
`))
	// the mark alone: the quick settings tile, the notification
	write(filepath.Join(res, "drawable", "ic_mark.xml"), []byte(icon.Vector()))
	write(filepath.Join(res, "mipmap-anydpi-v26", "ic_launcher.xml"), []byte(`<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@color/icon_background" />
    <foreground android:drawable="@mipmap/ic_launcher_foreground" />
</adaptive-icon>
`))

	// banner: the icon centred on the app's near-black background
	banner := image.NewNRGBA(image.Rect(0, 0, 320, 180))
	draw.Draw(banner, banner.Bounds(), &image.Uniform{color.NRGBA{0x07, 0x07, 0x07, 0xff}}, image.Point{}, draw.Src)
	draw.Draw(banner, image.Rect(100, 30, 220, 150), icon.Draw(icon.App, 120), image.Point{}, draw.Over)
	write(filepath.Join(tvRes, "drawable-xhdpi", "banner.png"), encode(banner))
}

func encode(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func write(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		panic(err)
	}
}
