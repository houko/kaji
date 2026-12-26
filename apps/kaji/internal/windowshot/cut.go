package windowshot

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"

	"golang.org/x/image/draw"
)

// Region is a part of a window in points from its top left.
type Region struct{ X, Y, Width, Height float64 }

// Cutting is a picture of a window or a part of it.
type Cutting struct {
	PNG           []byte
	Width, Height int
	// Scale is the number of its pixels per point of the window.
	Scale float64
	// Reduced means it was made smaller to fit the byte limit.
	Reduced bool
}

// Cut takes region out of data, a PNG of a window that is width by height points, or keeps all of it for a nil region. The pixels stay as they are, so a small region shows every detail; only a picture over maxBytes is made smaller.
func Cut(data []byte, width, height float64, region *Region, maxBytes int) (Cutting, error) {
	if width <= 0 || height <= 0 {
		return Cutting{}, errors.New("the window has no size")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Cutting{}, fmt.Errorf("read the picture of the window: %w", err)
	}
	scale := float64(cfg.Width) / width
	if region == nil && len(data) <= maxBytes {
		return Cutting{PNG: data, Width: cfg.Width, Height: cfg.Height, Scale: scale}, nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return Cutting{}, fmt.Errorf("read the picture of the window: %w", err)
	}
	b := img.Bounds()
	if region != nil {
		if region.X >= width || region.Y >= height {
			return Cutting{}, fmt.Errorf("the region is outside the window, which is %.0f x %.0f points", width, height)
		}
		b = image.Rect(
			b.Min.X+int(math.Floor(region.X*scale)), b.Min.Y+int(math.Floor(region.Y*scale)),
			b.Min.X+int(math.Ceil(min(region.X+region.Width, width)*scale)), b.Min.Y+int(math.Ceil(min(region.Y+region.Height, height)*scale)),
		).Intersect(b)
		if b.Empty() {
			return Cutting{}, errors.New("the region has no pixels")
		}
	}
	// Every pass aims a little below the limit, as a smaller picture does not compress quite as well.
	for w := b.Dx(); w > 0; {
		h := max(1, int(math.Round(float64(b.Dy())*float64(w)/float64(b.Dx()))))
		out := image.NewNRGBA(image.Rect(0, 0, w, h))
		if w == b.Dx() {
			draw.Copy(out, image.Point{}, img, b, draw.Src, nil)
		} else {
			draw.CatmullRom.Scale(out, out.Bounds(), img, b, draw.Src, nil)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, out); err != nil {
			return Cutting{}, err
		}
		if buf.Len() <= maxBytes {
			return Cutting{PNG: buf.Bytes(), Width: w, Height: h, Scale: scale * float64(w) / float64(b.Dx()), Reduced: w != b.Dx()}, nil
		}
		w = min(w-1, int(float64(w)*math.Sqrt(float64(maxBytes)/float64(buf.Len()))*0.9))
	}
	return Cutting{}, errors.New("the picture does not fit the size limit")
}
