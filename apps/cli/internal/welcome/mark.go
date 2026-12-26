//go:build !js

package welcome

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// markPNG is the Kaji mark of apps/kaji/assets/IconForeground.png, two pixels wide and two high for each character cell.
//
//go:embed mark.png
var markPNG []byte

// quadrants has the block character whose upper left, upper right, lower left and lower right quarters are the bits 1, 2, 4 and 8.
var quadrants = []rune(" ▘▝▀▖▌▞▛▗▚▐▜▄▙▟█")

// markLines draws the mark in block characters, one string for each line, all equally wide.
func markLines(p palette) []string {
	img, err := png.Decode(bytes.NewReader(markPNG))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	var lines []string
	for y := b.Min.Y; y+1 < b.Max.Y; y += 2 {
		var line strings.Builder
		for x := b.Min.X; x+1 < b.Max.X; x += 2 {
			line.WriteString(markCell(img, x, y, p))
		}
		lines = append(lines, line.String())
	}
	return lines
}

// markCell draws four pixels as one character. A character has two colors, so the pixels of a full cell are split into a dark and a light group; elsewhere the background of the terminal has to show through.
func markCell(img image.Image, x, y int, p palette) string {
	var px [4]color.NRGBA
	covered := 0
	lo, hi := 1<<30, -1
	for i := range px {
		px[i] = color.NRGBAModel.Convert(img.At(x+i%2, y+i/2)).(color.NRGBA)
		if px[i].A != 0 {
			covered |= 1 << i
			l := lightness(px[i])
			lo, hi = min(lo, l), max(hi, l)
		}
	}
	if covered == 0 {
		return " "
	}
	light := 0
	if covered == 15 && hi-lo > 60 {
		for i, c := range px {
			if lightness(c) > (lo+hi)/2 {
				light |= 1 << i
			}
		}
	}
	if light == 0 {
		return p.apply(ansi.Style{}.ForegroundColor(p.convert(average(px, covered))), string(quadrants[covered]))
	}
	style := ansi.Style{}.ForegroundColor(p.convert(average(px, light))).BackgroundColor(p.convert(average(px, covered&^light)))
	return p.apply(style, string(quadrants[light]))
}

func lightness(c color.NRGBA) int { return (3*int(c.R) + 6*int(c.G) + int(c.B)) / 10 }

func average(px [4]color.NRGBA, mask int) color.NRGBA {
	var r, g, b, n int
	for i, c := range px {
		if mask&(1<<i) != 0 {
			r, g, b, n = r+int(c.R), g+int(c.G), b+int(c.B), n+1
		}
	}
	return color.NRGBA{uint8(r / n), uint8(g / n), uint8(b / n), 255}
}
