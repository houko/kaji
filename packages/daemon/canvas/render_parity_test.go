//go:build !js

package canvas

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"
)

func TestDrawCapsuleShapes(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 120, 120))
	white := color.RGBA{255, 255, 255, 255}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 255
	}
	red := color.RGBA{220, 20, 40, 255}
	blue := color.RGBA{10, 60, 230, 255}
	green := color.RGBA{20, 180, 40, 255}

	// Horizontal, vertical, diagonal, and single-point dot capsules.
	drawCapsuleRGBA(img, red, Point{10, 20}, Point{90, 20}, 4)
	drawCapsuleRGBA(img, blue, Point{100, 10}, Point{100, 100}, 4)
	drawCapsuleRGBA(img, green, Point{15, 40}, Point{85, 110}, 5)
	drawCapsuleRGBA(img, red, Point{30, 95}, Point{30, 95}, 6)
	// Thin stroke (r < 0.5) should still render partial coverage without panicking.
	drawCapsuleRGBA(img, blue, Point{10, 5}, Point{50, 5}, 0.25)

	if got := img.RGBAAt(50, 20); got != red {
		t.Errorf("horizontal midpoint = %v, want %v", got, red)
	}
	if got := img.RGBAAt(100, 55); got != blue {
		t.Errorf("vertical midpoint = %v, want %v", got, blue)
	}
	if got := img.RGBAAt(50, 75); got != green {
		t.Errorf("diagonal midpoint = %v, want %v", got, green)
	}
	if got := img.RGBAAt(30, 95); got != red {
		t.Errorf("dot center = %v, want %v", got, red)
	}
	if got := img.RGBAAt(60, 50); got != white {
		t.Errorf("untouched pixel = %v, want %v", got, white)
	}
	if got := img.RGBAAt(30, 5); got == white {
		t.Errorf("thin stroke pixel remained white")
	}
}

func refDrawCapsuleRGBA(img *image.RGBA, col color.RGBA, a, b Point, r float64) {
	if r <= 0 || col.A == 0 {
		return
	}
	bounds := img.Bounds()
	rOut := r + 0.5
	rIn := max(0.0, r-0.5)
	rOutSq := rOut * rOut
	rInSq := rIn * rIn
	maxCov := min(1.0, 2*r)
	yMin := max(bounds.Min.Y, int(math.Floor(min(a[1], b[1])-rOut)))
	yMax := min(bounds.Max.Y, int(math.Ceil(max(a[1], b[1])+rOut)))
	xMin := max(bounds.Min.X, int(math.Floor(min(a[0], b[0])-rOut)))
	xMax := min(bounds.Max.X, int(math.Ceil(max(a[0], b[0])+rOut)))
	ax, ay := a[0], a[1]
	dx, dy := b[0]-ax, b[1]-ay
	lenSq := dx*dx + dy*dy
	sr, sg, sb, sa := uint32(col.R), uint32(col.G), uint32(col.B), uint32(col.A)
	for y := yMin; y < yMax; y++ {
		vy := float64(y) + 0.5 - ay
		for x := xMin; x < xMax; x++ {
			vx := float64(x) + 0.5 - ax
			var d2 float64
			if lenSq > 0 {
				t := (vx*dx + vy*dy) / lenSq
				if t < 0 {
					d2 = vx*vx + vy*vy
				} else if t > 1 {
					ex, ey := vx-dx, vy-dy
					d2 = ex*ex + ey*ey
				} else {
					ex, ey := vx-t*dx, vy-t*dy
					d2 = ex*ex + ey*ey
				}
			} else {
				d2 = vx*vx + vy*vy
			}
			off := (y-bounds.Min.Y)*img.Stride + (x-bounds.Min.X)*4
			if d2 <= rInSq {
				img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3] = col.R, col.G, col.B, 255
			} else if d2 < rOutSq {
				cov := min(maxCov, rOut-math.Sqrt(d2))
				if cov > 0 {
					alpha := uint32(cov*float64(sa) + 0.5)
					if alpha >= 255 {
						img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3] = col.R, col.G, col.B, 255
					} else if alpha > 0 {
						inv := 255 - alpha
						img.Pix[off] = uint8((sr*alpha + uint32(img.Pix[off])*inv + 127) / 255)
						img.Pix[off+1] = uint8((sg*alpha + uint32(img.Pix[off+1])*inv + 127) / 255)
						img.Pix[off+2] = uint8((sb*alpha + uint32(img.Pix[off+2])*inv + 127) / 255)
						img.Pix[off+3] = uint8(alpha + (uint32(img.Pix[off+3])*inv+127)/255)
					}
				}
			}
		}
	}
}

func TestBoardImageParallelAndInnerSpanParity(t *testing.T) {
	board := buildPopulatedBoard(t, 12, 2, 10)
	// Also include thin strokes (r < 0.5) and thick strokes (r = 12).
	w, err := board.Join("edge", "Edge")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Queue(
		Stroke{Color: "#ff0055", Width: 0.5, Layer: 0, Points: []Point{{10, 10}, {200, 10}, {200, 300}}},
		Stroke{Color: "#00aa44", Width: 24, Layer: 4, Points: []Point{{50, 50}, {450, 420}, {120, 600}}},
		Stroke{Color: "#112233", Width: 10, Layer: 2, Points: []Point{{300, 300}}},
	); err != nil {
		t.Fatal(err)
	}
	for range 60 {
		board.Step(Tick)
	}

	got := board.Image()

	// Render reference sequentially using naive pixel-by-pixel scalar capsule rasterizer.
	ref := image.NewRGBA(image.Rect(0, 0, board.width, board.height))
	for i := range ref.Pix {
		ref.Pix[i] = 0xff
	}
	lines := make([]line, len(board.lines))
	for i, l := range board.lines {
		lines[i] = line{Line: l.Line, points: slices.Clone(l.points)}
	}
	slices.SortStableFunc(lines, func(a, b line) int { return a.Layer - b.Layer })
	for _, l := range lines {
		if len(l.points) == 0 {
			continue
		}
		col := hex(l.Color)
		r := l.Width / 2
		from := l.points[0]
		for _, to := range l.points[min(1, len(l.points)-1):] {
			refDrawCapsuleRGBA(ref, col, from, to, r)
			from = to
		}
	}
	if !bytes.Equal(got.Pix, ref.Pix) {
		for y := 0; y < board.height; y++ {
			for x := 0; x < board.width; x++ {
				if g, want := got.RGBAAt(x, y), ref.RGBAAt(x, y); g != want {
					t.Fatalf("pixel mismatch at (%d,%d): got %v, want %v", x, y, g, want)
				}
			}
		}
	}
}
