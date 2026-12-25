package remotedesktop

import (
	"image"
	"math"
	"testing"
)

func makePatternRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			row[off] = byte((x*3 + y) & 0xff)
			row[off+1] = byte((x + y*5) & 0xff)
			row[off+2] = byte((x ^ y) & 0xff)
			row[off+3] = 0xff
		}
	}
	return img
}

func paintRect(img *image.RGBA, r image.Rectangle, delta byte) {
	r = r.Intersect(img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			off := img.PixOffset(x, y)
			img.Pix[off] += delta
			img.Pix[off+1] += delta
			img.Pix[off+2] += delta
		}
	}
}

func BenchmarkChangedRectsUnchanged1080p(b *testing.B) {
	prev := makePatternRGBA(1920, 1080)
	cur := image.NewRGBA(prev.Bounds())
	copy(cur.Pix, prev.Pix)
	b.SetBytes(int64(len(cur.Pix)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rects, key := changedRects(prev, cur)
		if key || len(rects) != 0 {
			b.Fatalf("expected unchanged, got key=%v rects=%d", key, len(rects))
		}
	}
}

func BenchmarkChangedRectsSmallDirty1080p(b *testing.B) {
	prev := makePatternRGBA(1920, 1080)
	cur := image.NewRGBA(prev.Bounds())
	copy(cur.Pix, prev.Pix)
	// Two small dirty areas (~2% of screen, typical typing/cursor updates).
	paintRect(cur, image.Rect(120, 100, 320, 180), 17)
	paintRect(cur, image.Rect(1200, 700, 1400, 760), 23)
	b.SetBytes(int64(len(cur.Pix)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rects, key := changedRects(prev, cur)
		if key || len(rects) == 0 {
			b.Fatalf("expected small dirty rects, got key=%v rects=%d", key, len(rects))
		}
	}
}

func BenchmarkChangedRectsMostlyDirty1080p(b *testing.B) {
	prev := makePatternRGBA(1920, 1080)
	cur := image.NewRGBA(prev.Bounds())
	copy(cur.Pix, prev.Pix)
	paintRect(cur, image.Rect(0, 0, 1920, 900), 11)
	b.SetBytes(int64(len(cur.Pix)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rects, key := changedRects(prev, cur)
		if !key || len(rects) != 1 {
			b.Fatalf("expected keyframe, got key=%v rects=%d", key, len(rects))
		}
	}
}

func BenchmarkScaleIntoRetina2x(b *testing.B) {
	src := makePatternRGBA(3024, 1964)
	dst := image.NewRGBA(image.Rect(0, 0, 1512, 982))
	b.SetBytes(int64(len(src.Pix)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scaleInto(dst, src)
	}
}

func BenchmarkScaleIntoArbitrary(b *testing.B) {
	src := makePatternRGBA(3024, 1964)
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 831))
	b.SetBytes(int64(len(src.Pix)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scaleInto(dst, src)
	}
}

func BenchmarkEncodeRects8Dirty(b *testing.B) {
	frame := makePatternRGBA(1920, 1080)
	rects := []image.Rectangle{
		image.Rect(0, 0, 256, 128),
		image.Rect(320, 128, 640, 256),
		image.Rect(704, 256, 1024, 384),
		image.Rect(1088, 384, 1408, 512),
		image.Rect(128, 512, 448, 640),
		image.Rect(512, 640, 832, 768),
		image.Rect(960, 768, 1280, 896),
		image.Rect(1408, 896, 1728, 1024),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, jpegs, err := encodeRects(frame, rects, defaultQuality)
		if err != nil || len(jpegs) != len(rects) {
			b.Fatalf("encodeRects failed: %v", err)
		}
	}
}

func TestScaleBox2xAndBilinearParity(t *testing.T) {
	// Odd destination width tests the 2-pixel unroll tail in scaleBox2xRGBA.
	src := makePatternRGBA(130, 66)
	dst := image.NewRGBA(image.Rect(0, 0, 65, 33))
	scaleBox2xRGBA(dst, src)
	for y := 0; y < 33; y++ {
		for x := 0; x < 65; x++ {
			o00 := src.PixOffset(x*2, y*2)
			o01 := src.PixOffset(x*2+1, y*2)
			o10 := src.PixOffset(x*2, y*2+1)
			o11 := src.PixOffset(x*2+1, y*2+1)
			do := dst.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				want := uint8((int(src.Pix[o00+c]) + int(src.Pix[o01+c]) + int(src.Pix[o10+c]) + int(src.Pix[o11+c]) + 2) >> 2)
				if got := dst.Pix[do+c]; got != want {
					t.Fatalf("scaleBox2x (%d,%d) ch%d: got %d want %d", x, y, c, got, want)
				}
			}
		}
	}

	// Verify changedRects on 1080p unchanged, small dirty, and keyframe threshold.
	prev := makePatternRGBA(1920, 1080)
	cur := image.NewRGBA(prev.Bounds())
	copy(cur.Pix, prev.Pix)
	if rects, key := changedRects(prev, cur); key || len(rects) != 0 {
		t.Fatalf("unchanged: got key=%v rects=%v", key, rects)
	}
	paintRect(cur, image.Rect(128, 128, 256, 256), 9)
	rects, key := changedRects(prev, cur)
	if key || len(rects) != 1 || rects[0] != image.Rect(128, 128, 256, 256) {
		t.Fatalf("single dirty block: got key=%v rects=%v", key, rects)
	}
	paintRect(cur, image.Rect(0, 0, 1920, 900), 3)
	if rects, key := changedRects(prev, cur); !key || len(rects) != 1 || rects[0] != prev.Bounds() {
		t.Fatalf("mostly dirty keyframe: got key=%v rects=%v", key, rects)
	}

	// Verify parallel band-0-clean & vertical column merging on 1080p.
	copy(cur.Pix, prev.Pix)
	paintRect(cur, image.Rect(64, 64, 192, 192), 5)
	paintRect(cur, image.Rect(1856, 1024, 1920, 1080), 7) // bottom-right partial tile
	rects, key = changedRects(prev, cur)
	if key || len(rects) != 2 || rects[0] != image.Rect(64, 64, 192, 192) || rects[1] != image.Rect(1856, 1024, 1920, 1080) {
		t.Fatalf("two dirty regions: got key=%v rects=%v", key, rects)
	}

	// Verify scaleBilinearRGBA matches reference fixed-point bilinear pixel-for-pixel across clamped edges & odd widths.
	srcB := makePatternRGBA(131, 67)
	dstB := image.NewRGBA(image.Rect(0, 0, 57, 29))
	scaleBilinearRGBA(dstB, srcB)
	xRatio := float64(131) / float64(57)
	yRatio := float64(67) / float64(29)
	for y := 0; y < 29; y++ {
		fy := (float64(y)+0.5)*yRatio - 0.5
		var y0, y1 int
		var wy uint64
		if fy <= 0 {
			y0, y1, wy = 0, 0, 0
		} else if fy >= 66 {
			y0, y1, wy = 66, 66, 0
		} else {
			y0 = int(fy)
			y1 = y0 + 1
			wy = uint64(math.Round((fy - float64(y0)) * 256))
		}
		iwy := 256 - wy
		for x := 0; x < 57; x++ {
			fx := (float64(x)+0.5)*xRatio - 0.5
			var x0, x1 int
			var wx uint64
			if fx <= 0 {
				x0, x1, wx = 0, 0, 0
			} else if fx >= 130 {
				x0, x1, wx = 130, 130, 0
			} else {
				x0 = int(fx)
				x1 = x0 + 1
				wx = uint64(math.Round((fx - float64(x0)) * 256))
			}
			iwx := 256 - wx
			o00 := srcB.PixOffset(x0, y0)
			o01 := srcB.PixOffset(x1, y0)
			o10 := srcB.PixOffset(x0, y1)
			o11 := srcB.PixOffset(x1, y1)
			do := dstB.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				v0 := uint64(srcB.Pix[o00+c])*iwx + uint64(srcB.Pix[o01+c])*wx
				v1 := uint64(srcB.Pix[o10+c])*iwx + uint64(srcB.Pix[o11+c])*wx
				want := uint8((v0*iwy + v1*wy + 32768) >> 16)
				if got := dstB.Pix[do+c]; got != want {
					t.Fatalf("scaleBilinear (%d,%d) ch%d: got %d want %d", x, y, c, got, want)
				}
			}
		}
	}
}
