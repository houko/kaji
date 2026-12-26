//go:build !js

package welcome

import (
	"image/color"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// wordmark spells KAJI in pixels. Two rows of them make one line of text, so that a pixel is about as wide as high.
var wordmark = []string{
	"##...##....####........##..##",
	"##..##....##..##.......##..##",
	"##.##....##....##......##..##",
	"####.....##....##......##..##",
	"####.....########......##..##",
	"##.##....##....##..##..##..##",
	"##..##...##....##..##..##..##",
	"##...##..##....##...####...##",
}

// The letters go from one blue of the app icon to the other. A lighter end could not be read on white.
var wordmarkFrom, wordmarkTo = color.NRGBA{0x23, 0x73, 0xfc, 0xff}, color.NRGBA{0x00, 0xa6, 0xff, 0xff}

// wordmarkLines draws the wordmark, one string for each line, all equally wide.
func wordmarkLines(p palette) []string {
	var lines []string
	for y := 0; y+1 < len(wordmark); y += 2 {
		var line strings.Builder
		width := len(wordmark[y])
		for x := range width {
			cell := " "
			switch upper, lower := wordmark[y][x] == '#', wordmark[y+1][x] == '#'; {
			case upper && lower:
				cell = "█"
			case upper:
				cell = "▀"
			case lower:
				cell = "▄"
			}
			if cell != " " {
				cell = p.apply(ansi.Style{}.ForegroundColor(p.convert(mix(wordmarkFrom, wordmarkTo, x, width-1))), cell)
			}
			line.WriteString(cell)
		}
		lines = append(lines, line.String())
	}
	return lines
}

// mix is the color n/of on the way from a to b.
func mix(a, b color.NRGBA, n, of int) color.NRGBA {
	at := func(a, b uint8) uint8 { return uint8(int(a) + (int(b)-int(a))*n/of) }
	return color.NRGBA{at(a.R, b.R), at(a.G, b.G), at(a.B, b.B), 0xff}
}
