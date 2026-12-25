//go:build !js

package canvas

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strconv"

	"golang.org/x/image/vector"
)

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
	for _, l := range lines {
		src := image.NewUniform(hex(l.Color))
		from := l.points[0]
		for _, to := range l.points[min(1, len(l.points)-1):] {
			capsule(img, src, from, to, l.Width/2)
			from = to
		}
	}
	return img
}

func hex(s string) color.RGBA {
	v, _ := strconv.ParseUint(s[1:], 16, 32)
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

// capsule fills a line from a to b with round ends of radius r, as far as it is on img: the rasterizer clips the shape to its own size but not to the image.
func capsule(img *image.RGBA, src image.Image, a, b Point, r float64) {
	box := image.Rect(int(math.Floor(min(a[0], b[0])-r)), int(math.Floor(min(a[1], b[1])-r)), int(math.Ceil(max(a[0], b[0])+r)), int(math.Ceil(max(a[1], b[1])+r))).Intersect(img.Bounds())
	if box.Empty() {
		return
	}
	z := vector.NewRasterizer(box.Dx(), box.Dy())
	dir := math.Atan2(b[1]-a[1], b[0]-a[0])
	const n = 12 // points per half circle
	for i := range 2 * (n + 1) {
		c, turn := b, float64(i)
		if i > n {
			c, turn = a, float64(i-1)
		}
		t := dir - math.Pi/2 + turn*math.Pi/n
		x, y := float32(c[0]+r*math.Cos(t)-float64(box.Min.X)), float32(c[1]+r*math.Sin(t)-float64(box.Min.Y))
		if i == 0 {
			z.MoveTo(x, y)
		} else {
			z.LineTo(x, y)
		}
	}
	z.ClosePath()
	z.Draw(img, box, src, image.Point{})
}
