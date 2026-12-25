//go:build !js

package canvas

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"

	"golang.org/x/image/vector"
)

const capsuleSteps = 12 // points per half circle

// capsuleUnit holds precomputed (cos, sin) offsets around a unit capsule so rasterizing segments needs no Atan2/Cos/Sin calls.
var capsuleUnit = func() [2 * (capsuleSteps + 1)][2]float64 {
	var tbl [2 * (capsuleSteps + 1)][2]float64
	for i := range tbl {
		turn := float64(i)
		if i > capsuleSteps {
			turn = float64(i - 1)
		}
		t := -math.Pi/2 + turn*math.Pi/capsuleSteps
		tbl[i] = [2]float64{math.Cos(t), math.Sin(t)}
	}
	return tbl
}()

// Image is the picture as a worker looks at it, without pointers.
func (b *Board) Image() *image.RGBA {
	b.mu.Lock()
	lines := make([]line, len(b.lines))
	for i, l := range b.lines {
		lines[i] = line{Line: l.Line, points: slices.Clone(l.points)}
	}
	width, height := b.width, b.height
	b.mu.Unlock()
	slices.SortStableFunc(lines, func(a, b line) int { return a.Layer - b.Layer })
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	var z vector.Rasterizer
	var uniform image.Uniform
	for _, l := range lines {
		if len(l.points) == 0 {
			continue
		}
		uniform.C = hex(l.Color)
		from := l.points[0]
		for _, to := range l.points[min(1, len(l.points)-1):] {
			capsuleWith(&z, img, &uniform, from, to, l.Width/2)
			from = to
		}
	}
	return img
}

func hexNibble(c byte) uint8 {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	default:
		return 0
	}
}

func hex(s string) color.RGBA {
	if len(s) < 7 {
		return color.RGBA{0, 0, 0, 255}
	}
	return color.RGBA{
		hexNibble(s[1])<<4 | hexNibble(s[2]),
		hexNibble(s[3])<<4 | hexNibble(s[4]),
		hexNibble(s[5])<<4 | hexNibble(s[6]),
		255,
	}
}

// capsule fills a line from a to b with round ends of radius r, as far as it is on img: the rasterizer clips the shape to its own size but not to the image.
func capsule(img *image.RGBA, src image.Image, a, b Point, r float64) {
	var z vector.Rasterizer
	capsuleWith(&z, img, src, a, b, r)
}

func capsuleWith(z *vector.Rasterizer, img *image.RGBA, src image.Image, a, b Point, r float64) {
	box := image.Rect(int(math.Floor(min(a[0], b[0])-r)), int(math.Floor(min(a[1], b[1])-r)), int(math.Ceil(max(a[0], b[0])+r)), int(math.Ceil(max(a[1], b[1])+r))).Intersect(img.Bounds())
	if box.Empty() {
		return
	}
	z.Reset(box.Dx(), box.Dy())
	dx, dy := b[0]-a[0], b[1]-a[1]
	cosDir, sinDir := 1.0, 0.0
	if dist := math.Sqrt(dx*dx + dy*dy); dist > 0 {
		inv := 1.0 / dist
		cosDir, sinDir = dx*inv, dy*inv
	}
	minX, minY := float64(box.Min.X), float64(box.Min.Y)
	for i, u := range capsuleUnit {
		c := b
		if i > capsuleSteps {
			c = a
		}
		cosT := cosDir*u[0] - sinDir*u[1]
		sinT := sinDir*u[0] + cosDir*u[1]
		x, y := float32(c[0]+r*cosT-minX), float32(c[1]+r*sinT-minY)
		if i == 0 {
			z.MoveTo(x, y)
		} else {
			z.LineTo(x, y)
		}
	}
	z.ClosePath()
	z.Draw(img, box, src, image.Point{})
}
