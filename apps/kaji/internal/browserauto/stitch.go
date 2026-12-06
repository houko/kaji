package browserauto

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
)

// MaxFullPageSegments caps how many viewport frames a full-page screenshot stitches, which keeps the PNG within the session frame budget. Frames are stitched only where the target cannot render a whole page itself (core.Ref.Snapshot answers core.CodeUnavailable).
const MaxFullPageSegments = 12

// Segment is one viewport capture taken with the page scrolled to OffsetY CSS pixels.
type Segment struct {
	PNG     []byte
	OffsetY float64
}

// FullPageOffsets returns the scroll offsets that cover a page of scrollHeight CSS pixels with viewports of viewportHeight, the last one aligned to the bottom, and whether the page was longer than MaxFullPageSegments viewports.
func FullPageOffsets(scrollHeight, viewportHeight float64) ([]float64, bool) {
	if viewportHeight <= 0 || scrollHeight <= viewportHeight {
		return []float64{0}, false
	}
	n := int(math.Ceil(scrollHeight / viewportHeight))
	truncated := false
	if n > MaxFullPageSegments {
		n, truncated = MaxFullPageSegments, true
	}
	offsets := make([]float64, 0, n)
	for i := 0; i < n; i++ {
		y := float64(i) * viewportHeight
		if !truncated && y+viewportHeight > scrollHeight {
			y = scrollHeight - viewportHeight
		}
		offsets = append(offsets, y)
	}
	return offsets, truncated
}

// StitchPNG draws viewport captures into one image of the page's full height. viewportHeight converts CSS pixels to the captures' device pixels.
func StitchPNG(segments []Segment, viewportHeight float64) ([]byte, int, int, error) {
	if len(segments) == 0 || viewportHeight <= 0 {
		return nil, 0, 0, errors.New("no frames to stitch")
	}
	frames := make([]image.Image, len(segments))
	for i, s := range segments {
		img, err := png.Decode(bytes.NewReader(s.PNG))
		if err != nil {
			return nil, 0, 0, err
		}
		frames[i] = img
	}
	first := frames[0].Bounds()
	scale := float64(first.Dy()) / viewportHeight
	last := segments[len(segments)-1]
	height := int(math.Round(last.OffsetY*scale)) + frames[len(frames)-1].Bounds().Dy()
	canvas := image.NewRGBA(image.Rect(0, 0, first.Dx(), height))
	for i, f := range frames {
		y := int(math.Round(segments[i].OffsetY * scale))
		b := f.Bounds()
		draw.Draw(canvas, image.Rect(0, y, b.Dx(), y+b.Dy()), f, b.Min, draw.Src)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), canvas.Bounds().Dx(), canvas.Bounds().Dy(), nil
}

// PNGSize returns a PNG's pixel size.
func PNGSize(data []byte) (int, int, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	return cfg.Width, cfg.Height, nil
}

// StitchPNGWithin stitches segments into one PNG of at most maxBytes, dropping frames from the bottom of the page until it fits, and reports whether any were dropped. A single frame that is still too large is an error.
func StitchPNGWithin(segments []Segment, viewportHeight float64, maxBytes int) ([]byte, int, int, bool, error) {
	if len(segments) == 0 {
		return nil, 0, 0, false, errors.New("no frames to stitch")
	}
	for n := len(segments); n > 0; n /= 2 {
		var data []byte
		var w, h int
		var err error
		if n == 1 {
			data = segments[0].PNG
			w, h, err = PNGSize(data)
		} else {
			data, w, h, err = StitchPNG(segments[:n], viewportHeight)
		}
		if err != nil {
			return nil, 0, 0, false, err
		}
		if len(data) <= maxBytes {
			return data, w, h, n < len(segments), nil
		}
	}
	return nil, 0, 0, false, fmt.Errorf("the captured frame is larger than the %d MB screenshot limit", maxBytes>>20)
}

// CropPNGWithin returns a PNG of at most maxBytes: data itself when it fits, else its top part, halving the height until it fits, and reports whether it was cropped. An image a row high that is still too large is an error.
func CropPNGWithin(data []byte, maxBytes int) ([]byte, int, int, bool, error) {
	if len(data) <= maxBytes {
		w, h, err := PNGSize(data)
		return data, w, h, false, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, false, err
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, 0, 0, false, fmt.Errorf("cannot crop a %T", img)
	}
	b := img.Bounds()
	for h := b.Dy() / 2; h > 0; h /= 2 {
		var buf bytes.Buffer
		if err := png.Encode(&buf, sub.SubImage(image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+h))); err != nil {
			return nil, 0, 0, false, err
		}
		if buf.Len() <= maxBytes {
			return buf.Bytes(), b.Dx(), h, true, nil
		}
	}
	return nil, 0, 0, false, fmt.Errorf("the captured page is larger than the %d MB screenshot limit", maxBytes>>20)
}
