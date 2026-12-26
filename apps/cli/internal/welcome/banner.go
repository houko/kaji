//go:build !js

package welcome

import (
	"image/color"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The banners spell KAJI in blocks, and shadowed adds the shadow. All rows of a banner are equally long.
var (
	largeBanner = []string{
		"#####     #####        ########                  #####    #####",
		"#####   #####        ############                #####    #####",
		"###########        #####      #####              #####    #####",
		"###########        ################    #####     #####    #####",
		"#####   #####      #####      #####    #####     #####    #####",
		"#####     #####    #####      #####      ###########      #####",
	}
	smallBanner = []string{
		"##   ##   #####        ##  ##",
		"##  ##   ##   ##       ##  ##",
		"#####    #######       ##  ##",
		"##  ##   ##   ##  ##   ##  ##",
		"##   ##  ##   ##   #####   ##",
	}
)

// rainbow has the colors from the left to the right of the banner. All can be read on a dark and on a light background.
var rainbow = []color.NRGBA{
	{0x00, 0xb4, 0xd8, 0xff},
	{0x2c, 0x7d, 0xf7, 0xff},
	{0x7c, 0x5c, 0xff, 0xff},
	{0xe0, 0x45, 0xa8, 0xff},
	{0xff, 0x7a, 0x45, 0xff},
}

// With few colors, the nearest ones to those of rainbow would jump back and forth and make spots. rainbow256 goes the same way in even steps, and rainbow16 has one color for each letter.
var (
	rainbow256 = []ansi.IndexedColor{38, 39, 33, 69, 63, 99, 135, 171, 206, 205, 204, 209}
	rainbow16  = []ansi.BasicColor{ansi.Cyan, ansi.BrightBlue, ansi.Magenta, ansi.BrightRed}
)

// bannerLines draws the largest banner that fits into width columns, one string for each line, or nothing when none does.
func bannerLines(width int, p palette) []string {
	shape := largeBanner
	if width < len(shape[0])+1 {
		shape = smallBanner
	}
	if width < len(shape[0])+1 {
		return nil
	}
	var lines []string
	for y, row := range shadowed(shape) {
		var line strings.Builder
		for x, cell := range row {
			if cell == ' ' {
				line.WriteRune(cell)
				continue
			}
			// Each line starts a little further on, so that the colors run aslant.
			at := float64(x+2*y) / float64(len(row)+2*len(shape))
			var c ansi.Color
			switch {
			case p == color16:
				c = rainbow16[letterAt(shape, x)]
			case p == color256:
				c = rainbow256[int(at*float64(len(rainbow256)))]
			case cell == '█':
				c = gradient(at)
			default:
				c = mix(gradient(at), color.NRGBA{0x80, 0x80, 0x80, 0xff}, 0.45)
			}
			line.WriteString(p.apply(ansi.Style{}.ForegroundColor(c), string(cell)))
		}
		lines = append(lines, line.String())
	}
	return lines
}

// letterAt is the index of the letter in column x, or of the one before it when x is in its shadow or in a gap.
func letterAt(shape []string, x int) int {
	empty := func(x int) bool {
		return !slices.ContainsFunc(shape, func(row string) bool { return row[x] == '#' })
	}
	letter := 0
	for i := 1; i <= x && i < len(shape[0]); i++ {
		if empty(i-1) && !empty(i) {
			letter++
		}
	}
	return letter
}

// shadowed turns a shape into blocks with an outlined shadow to the right and below, which makes it a column wider and a line higher.
func shadowed(shape []string) [][]rune {
	filled := func(x, y int) bool {
		return y >= 0 && y < len(shape) && x >= 0 && x < len(shape[y]) && shape[y][x] == '#'
	}
	rows := make([][]rune, len(shape)+1)
	for y := range rows {
		for x := range len(shape[0]) + 1 {
			left, above, corner := filled(x-1, y), filled(x, y-1), filled(x-1, y-1)
			cell := ' '
			switch {
			case filled(x, y):
				cell = '█'
			case left && above:
				cell = '╔'
			case left && corner:
				cell = '║'
			case left:
				cell = '╗'
			case above && corner:
				cell = '═'
			case above:
				cell = '╚'
			case corner:
				cell = '╝'
			}
			rows[y] = append(rows[y], cell)
		}
	}
	return rows
}

// gradient is the color at a place from 0, the left, up to 1, the right.
func gradient(at float64) color.NRGBA {
	at *= float64(len(rainbow) - 1)
	i := min(int(at), len(rainbow)-2)
	return mix(rainbow[i], rainbow[i+1], at-float64(i))
}

// mix is the color on the way from a, at 0, to b, at 1.
func mix(a, b color.NRGBA, at float64) color.NRGBA {
	part := func(a, b uint8) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*at) }
	return color.NRGBA{part(a.R, b.R), part(a.G, b.G), part(a.B, b.B), 0xff}
}
