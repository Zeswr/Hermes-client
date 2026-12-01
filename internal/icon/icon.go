// Package icon draws the Hermes mark (Hermes' winged sandal) for
// every app: the Windows exe, window and tray, the Android launchers, the
// TV banner, the phone's quick settings tile and notification. It is drawn
// in code from the path below, so there are no binary assets to keep in
// sync.
package icon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"slices"
	"strconv"
)

// Path is the mark, a winged sandal (traced from the chosen drawing), in a
// 100x100 box, as SVG path data (M, L, C, Z; filled
// even-odd), which Android's vector drawables take as is. SetPath changes it.
var Path = "M17.2,88.7C17.1,88.6 15.4,88.4 13.5,88.2C2.5,87.1 0.0,86.3 0.0,83.9C0.0,82.6 0.9,81.6 2.2,81.2C3.4,80.9 10.8,81.3 13.0,81.7C14.6,82.0 17.4,82.5 20.6,83.0L22.0,83.2L21.8,82.1C21.3,80.0 19.4,76.8 17.5,74.9C16.3,73.7 16.0,73.7 14.1,73.7L12.1,73.7L13.1,72.8C13.7,72.3 14.3,72.0 14.5,72.0C14.7,72.0 14.9,71.9 14.9,71.7C15.0,71.5 18.3,69.4 19.7,68.7C20.0,68.5 24.3,73.0 24.3,73.5C24.3,73.7 24.4,74.0 24.6,74.1C24.9,74.2 27.0,77.7 27.0,78.0C27.0,78.2 27.3,78.7 27.5,79.3C27.8,79.8 28.1,80.8 28.3,81.5C28.5,83.1 28.9,83.4 30.6,83.2C31.8,83.0 31.9,82.9 31.8,82.0C31.6,80.1 28.3,72.9 26.9,71.5C26.6,71.1 26.4,70.7 26.4,70.5C26.4,70.4 25.6,69.5 24.7,68.5C23.7,67.5 23.0,66.6 23.0,66.4C23.0,66.2 24.1,65.2 25.4,64.3L27.9,62.5L28.8,63.6C30.9,66.1 32.2,68.1 34.1,72.0C35.9,75.7 37.0,78.5 37.3,80.3C37.5,80.9 37.7,81.5 37.8,81.6C38.0,81.7 39.7,81.3 41.6,80.6C46.2,79.2 47.9,78.8 51.3,78.5C52.8,78.4 54.1,78.1 54.1,78.0C54.1,77.0 49.2,71.8 46.3,69.6C45.4,69.0 44.5,68.2 44.2,67.8C43.9,67.5 43.6,67.2 43.4,67.2C43.2,67.2 39.4,64.9 38.7,64.3C37.9,63.7 31.4,60.5 30.9,60.5C30.6,60.5 30.4,60.4 30.4,60.3C30.4,60.0 34.1,56.7 35.1,56.0C36.0,55.5 36.1,55.5 37.5,56.2C38.8,56.9 41.8,58.6 44.0,60.0C45.6,61.0 49.9,64.1 50.3,64.5C50.6,64.8 51.4,65.5 52.0,65.9C52.7,66.4 54.1,67.7 55.2,68.8C57.0,70.4 57.3,70.6 57.4,70.0C57.6,68.2 56.4,66.2 53.9,64.4C52.1,63.0 51.8,62.2 52.3,59.9C52.6,58.9 53.0,57.8 53.2,57.5C53.8,56.9 58.8,56.9 58.8,57.5C58.8,57.8 58.6,58.2 58.4,58.4C58.2,58.6 58.0,59.9 58.0,61.3C57.9,63.8 58.3,65.0 61.2,70.7C61.4,71.0 61.5,71.6 61.5,71.9C61.5,72.2 61.6,72.7 61.8,72.8C61.9,73.0 62.3,74.1 62.5,75.2L62.9,77.3L65.2,77.2C67.0,77.2 67.7,77.3 67.9,77.7C68.4,78.5 68.3,82.7 67.8,82.9C67.5,83.0 65.8,83.1 63.8,83.3C54.7,83.8 48.0,84.7 42.2,86.2C40.8,86.5 38.7,87.1 36.7,87.5C33.4,88.3 30.9,88.6 24.3,88.7C20.5,88.8 17.3,88.8 17.2,88.7Z" +
	"M44.5,57.1C44.4,56.8 44.5,56.1 44.8,55.6C45.4,54.5 45.2,54.2 43.8,53.6C41.4,52.6 40.8,52.4 40.0,52.4C39.6,52.4 39.2,52.2 39.2,52.1C39.2,51.8 40.4,50.1 40.9,49.7C41.0,49.6 41.5,48.9 42.0,48.2C43.2,46.7 44.0,46.6 46.9,48.0C49.3,49.1 50.0,49.0 50.0,47.3C50.0,46.1 47.8,44.3 46.5,44.3C45.5,44.3 46.0,41.7 47.9,37.8C48.7,36.3 51.9,32.6 53.8,31.2C55.8,29.7 60.9,27.6 69.9,24.5C80.7,20.9 83.5,19.9 85.5,19.0C88.1,17.9 92.5,15.6 94.5,14.5C95.7,13.8 96.7,13.2 96.8,13.2C96.9,13.2 97.3,12.9 97.7,12.5C98.1,12.1 98.6,11.8 98.9,11.8C99.1,11.8 99.3,11.7 99.3,11.5C99.3,11.3 99.5,11.2 99.7,11.2C99.8,11.2 100.0,11.7 100.0,12.3C100.0,13.0 99.8,13.6 99.7,13.7C99.5,13.8 99.3,14.2 99.3,14.5C99.3,16.4 95.7,22.7 93.7,24.3C93.0,24.8 92.1,25.5 91.6,25.9C91.1,26.4 90.5,26.7 90.3,26.7C90.1,26.7 89.9,26.8 89.9,27.0C89.9,27.2 89.4,27.5 88.8,27.7C88.2,27.9 87.2,28.3 86.7,28.6C83.7,29.9 73.6,32.8 70.0,33.3C69.4,33.4 68.8,33.7 68.7,33.8C68.6,34.0 68.3,34.1 67.9,34.1C66.8,34.1 62.0,36.8 60.4,38.3C58.7,39.9 57.2,42.1 56.3,44.1C53.9,49.5 52.8,51.2 50.2,53.8C48.8,55.2 47.4,56.4 47.2,56.4C47.1,56.4 46.7,56.7 46.4,56.9C46.1,57.2 45.8,57.4 45.6,57.3C45.4,57.2 45.3,57.2 45.3,57.4C45.3,58.0 44.7,57.8 44.5,57.1Z" +
	"M64.7,54.8C64.6,54.7 62.1,54.5 59.3,54.4L54.1,54.2L54.9,53.3C55.4,52.7 55.7,52.2 55.7,52.0C55.7,51.9 55.9,51.5 56.2,51.3C56.4,51.1 56.8,50.5 57.0,50.0C60.8,41.4 61.6,40.3 65.7,38.2C68.1,37.0 68.5,36.9 74.7,35.3C80.4,33.8 85.6,32.2 87.3,31.4C90.7,29.9 92.2,29.2 93.7,28.3C95.5,27.2 95.7,27.5 94.6,30.0C92.9,33.7 92.0,35.1 89.5,37.5C87.4,39.5 85.6,40.6 82.3,41.9C80.0,42.8 75.2,43.7 67.2,44.8C65.6,45.1 62.8,46.2 62.8,46.7C62.8,47.1 69.3,47.0 73.6,46.6C78.1,46.2 80.5,45.7 84.5,44.7C86.0,44.3 86.2,44.7 85.2,45.9C84.8,46.2 84.6,46.6 84.7,46.7C85.0,47.0 79.8,52.0 78.5,52.6C77.8,52.9 77.1,53.3 77.0,53.4C76.9,53.5 75.8,53.9 74.6,54.3C72.8,54.9 71.6,55.1 68.7,55.1C66.6,55.1 64.9,55.0 64.7,54.8Z"

var (
	Background = color.NRGBA{0x0c, 0x0c, 0x0c, 0xff} // the app's surface
	Border     = color.NRGBA{0x2a, 0x2a, 0x2a, 0xff}
	Orange     = color.NRGBA{0xf7, 0x93, 0x1a, 0xff} // the app's accent
)

type pt struct{ x, y float64 }

// polygons are the mark, flattened; (cx, cy) the centre of its bounds.
var (
	polygons = parse(Path)
	cx, cy   = centre(polygons)
)

// SetPath replaces the mark.
func SetPath(d string) {
	Path = d
	polygons = parse(d)
	cx, cy = centre(polygons)
}

func centre(ps [][]pt) (float64, float64) {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range ps {
		for _, q := range p {
			minX, minY = math.Min(minX, q.x), math.Min(minY, q.y)
			maxX, maxY = math.Max(maxX, q.x), math.Max(maxY, q.y)
		}
	}
	return (minX + maxX) / 2, (minY + maxY) / 2
}

func parse(d string) [][]pt {
	var out [][]pt
	var cur []pt
	var nums []float64
	flush := func(cmd byte) {
		switch cmd {
		case 'M':
			cur = []pt{{nums[0], nums[1]}}
		case 'L':
			for i := 0; i+1 < len(nums); i += 2 {
				cur = append(cur, pt{nums[i], nums[i+1]})
			}
		case 'C':
			p0 := cur[len(cur)-1]
			p1, p2, p3 := pt{nums[0], nums[1]}, pt{nums[2], nums[3]}, pt{nums[4], nums[5]}
			const steps = 24
			for s := 1; s <= steps; s++ {
				t := float64(s) / steps
				a, b, c, e := (1-t)*(1-t)*(1-t), 3*(1-t)*(1-t)*t, 3*(1-t)*t*t, t*t*t
				cur = append(cur, pt{a*p0.x + b*p1.x + c*p2.x + e*p3.x, a*p0.y + b*p1.y + c*p2.y + e*p3.y})
			}
		case 'Z':
			out = append(out, cur)
		}
		nums = nums[:0]
	}
	var cmd byte
	for _, tok := range regexp.MustCompile(`[MLCZ]|-?[0-9.]+`).FindAllString(d, -1) {
		if c := tok[0]; c == 'M' || c == 'L' || c == 'C' || c == 'Z' {
			if cmd != 0 {
				flush(cmd)
			}
			cmd = c
			continue
		}
		v, err := strconv.ParseFloat(tok, 64)
		if err != nil {
			panic(err)
		}
		nums = append(nums, v)
	}
	flush(cmd)
	return out
}

// inMark tells whether (u, v), in the mark's box (0..1, centred), is in the
// mark: even-odd over all its outlines, so holes stay holes.
func inMark(u, v float64) bool {
	x, y := cx+(u-0.5)*100, cy+(v-0.5)*100
	in := false
	for _, poly := range polygons {
		for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
			a, b := poly[i], poly[j]
			if (a.y > y) != (b.y > y) && x < (b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x {
				in = !in
			}
		}
	}
	return in
}

// Style is how an icon is drawn.
type Style struct {
	Background color.NRGBA // zero: transparent, the mark alone
	Border     color.NRGBA // zero: none
	Mark       color.NRGBA
	Scale      float64 // the mark's share of the icon: 0.8 fills it
}

// App is the application icon: the orange wing on the dark tile.
var App = Style{Background: Background, Border: Border, Mark: Orange, Scale: 0.8}

// Draw renders the icon with 4x4 supersampling for smooth edges: a
// rounded square (when there is a background) with the mark.
func Draw(s Style, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	const pad, radius, ring = 0.02, 0.24, 0.025
	tile := s.Background.A != 0
	rows := make([][]float64, ss) // where each sample row crosses the mark
	for y := 0; y < size; y++ {
		for sy := 0; sy < ss; sy++ {
			v := (float64(y) + (float64(sy)+0.5)/ss) / float64(size)
			rows[sy] = crossings(0.5 + (v-0.5)/s.Scale)
		}
		for x := 0; x < size; x++ {
			var r, g, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(x) + (float64(sx)+0.5)/ss) / float64(size)
					v := (float64(y) + (float64(sy)+0.5)/ss) / float64(size)
					var c color.NRGBA
					switch {
					case inRow(rows[sy], 0.5+(u-0.5)/s.Scale) && (!tile || inRounded(u, v, pad, radius)):
						c = s.Mark
					case !tile || !inRounded(u, v, pad, radius):
						continue
					case s.Border.A != 0 && !inRounded(u, v, pad+ring, radius-ring):
						c = s.Border
					default:
						c = s.Background
					}
					ca := float64(c.A) / 255
					r += float64(c.R) * ca
					g += float64(c.G) * ca
					b += float64(c.B) * ca
					a += ca
				}
			}
			if a == 0 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(math.Round(a / ss / ss * 255))})
		}
	}
	return img
}

// crossings are the x (in the mark's path units) where the row v of the
// mark's box crosses its outlines, sorted: inMark's even-odd test, worked out
// once for a whole row instead of for each point of it.
func crossings(v float64) []float64 {
	y := cy + (v-0.5)*100
	var xs []float64
	for _, poly := range polygons {
		for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
			a, b := poly[i], poly[j]
			if (a.y > y) != (b.y > y) {
				xs = append(xs, (b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x)
			}
		}
	}
	slices.Sort(xs)
	return xs
}

// inRow: the point u of the row is in the mark when an odd number of the
// row's crossings lie right of it (inMark's x < crossing).
func inRow(xs []float64, u float64) bool {
	x := cx + (u-0.5)*100
	n, _ := slices.BinarySearch(xs, x) // crossings < x
	for n < len(xs) && xs[n] <= x {    // and == x: not right of it
		n++
	}
	return (len(xs)-n)%2 == 1
}

func inRounded(u, v, pad, r float64) bool {
	lo, hi := pad+r, 1-pad-r
	dx := math.Max(0, math.Max(lo-u, u-hi))
	dy := math.Max(0, math.Max(lo-v, v-hi))
	return u >= pad && u <= 1-pad && v >= pad && v <= 1-pad && dx*dx+dy*dy <= r*r
}

// PNG encodes Draw.
func PNG(s Style, size int) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, Draw(s, size))
	return buf.Bytes()
}

// Vector is the mark as an Android vector drawable (the tile, the
// notification): white, the system tints it.
func Vector() string {
	return `<?xml version="1.0" encoding="utf-8"?>
<!-- the Hermes wing (internal/icon); written by tools/genandroid -->
<vector xmlns:android="http://schemas.android.com/apk/res/android"
    android:width="24dp" android:height="24dp"
    android:viewportWidth="100" android:viewportHeight="100">
    <path android:fillColor="#FFFFFFFF" android:fillType="evenOdd"
        android:pathData="` + Path + `"/>
</vector>
`
}
