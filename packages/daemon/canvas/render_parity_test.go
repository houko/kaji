//go:build !js

package canvas

import (
	"image"
	"image/color"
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
