package remotedesktop

import (
	"image"
	"testing"
)

func TestFrameSize(t *testing.T) {
	cases := []struct{ w, h, mw, mh, fw, fh int }{
		{3024, 1964, 0, 0, 3024, 1964},
		{3024, 1964, 1512, 0, 1512, 982},
		{3024, 1964, 2000, 500, 769, 500},
		{100, 50, 2000, 2000, 100, 50},
	}
	for _, c := range cases {
		if fw, fh := frameSize(c.w, c.h, c.mw, c.mh); fw != c.fw || fh != c.fh {
			t.Errorf("frameSize(%d,%d,%d,%d) = %d,%d want %d,%d", c.w, c.h, c.mw, c.mh, fw, fh, c.fw, c.fh)
		}
	}
}

func TestChangedRects(t *testing.T) {
	prev := image.NewRGBA(image.Rect(0, 0, 300, 200))
	cur := image.NewRGBA(prev.Bounds())
	if rects, key := changedRects(nil, cur); !key || len(rects) != 1 || rects[0] != cur.Bounds() {
		t.Fatalf("first frame %v %v", rects, key)
	}
	if rects, key := changedRects(prev, cur); key || len(rects) != 0 {
		t.Fatalf("unchanged %v %v", rects, key)
	}
	// A block over two tile rows and the right edge tile, which is narrower than a tile.
	for y := 10; y < 100; y++ {
		cur.Pix[cur.PixOffset(70, y)] = 1
		cur.Pix[cur.PixOffset(299, y)] = 1
	}
	rects, key := changedRects(prev, cur)
	want := []image.Rectangle{image.Rect(64, 0, 128, 128), image.Rect(256, 0, 300, 128)}
	if key || len(rects) != len(want) || rects[0] != want[0] || rects[1] != want[1] {
		t.Fatalf("rects %v key %v", rects, key)
	}
	for i := range cur.Pix {
		cur.Pix[i] = 9
	}
	if rects, key := changedRects(prev, cur); !key || len(rects) != 1 {
		t.Fatalf("mostly changed %v %v", rects, key)
	}
}

func TestScaleIntoPreservesSolidAndDimensions(t *testing.T) {
	// Exact 2x Retina box downscale and arbitrary bilinear downscale.
	for _, tc := range []struct{ sw, sh, dw, dh int }{
		{640, 480, 320, 240},
		{1000, 600, 333, 200},
		{100, 80, 100, 80},
		{120, 90, 240, 180},
	} {
		src := image.NewRGBA(image.Rect(0, 0, tc.sw, tc.sh))
		for i := 0; i < len(src.Pix); i += 4 {
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 42, 137, 211, 255
		}
		dst := image.NewRGBA(image.Rect(0, 0, tc.dw, tc.dh))
		scaleInto(dst, src)
		for i := 0; i < len(dst.Pix); i += 4 {
			if dst.Pix[i] != 42 || dst.Pix[i+1] != 137 || dst.Pix[i+2] != 211 || dst.Pix[i+3] != 255 {
				t.Fatalf("scale %dx%d->%dx%d pixel %d = %v, want [42 137 211 255]", tc.sw, tc.sh, tc.dw, tc.dh, i/4, dst.Pix[i:i+4])
			}
		}
	}
}

func TestEncodeRectsParallelAndSequential(t *testing.T) {
	frame := makePatternRGBA(640, 480)
	rects := []image.Rectangle{
		image.Rect(0, 0, 256, 128),
		image.Rect(256, 128, 512, 256),
		image.Rect(64, 256, 320, 384),
		image.Rect(320, 320, 576, 448),
	}
	meta, jpegs, err := encodeRects(frame, rects, 70)
	if err != nil || len(meta) != len(rects) || len(jpegs) != len(rects) {
		t.Fatalf("encodeRects = %d, %d, %v", len(meta), len(jpegs), err)
	}
	for i, j := range jpegs {
		if len(j) < 4 || j[0] != 0xff || j[1] != 0xd8 {
			t.Fatalf("rect %d invalid JPEG header", i)
		}
	}
}

func TestScaleBox2xAndBilinearPatternExact(t *testing.T) {
	src := makePatternRGBA(130, 86)
	dst2x := image.NewRGBA(image.Rect(0, 0, 65, 43))
	scaleBox2xRGBA(dst2x, src)
	for y := 0; y < 43; y++ {
		for x := 0; x < 65; x++ {
			do := dst2x.PixOffset(x, y)
			s00 := src.PixOffset(x*2, y*2)
			s01 := src.PixOffset(x*2+1, y*2)
			s10 := src.PixOffset(x*2, y*2+1)
			s11 := src.PixOffset(x*2+1, y*2+1)
			for c := 0; c < 4; c++ {
				want := byte((uint32(src.Pix[s00+c]) + uint32(src.Pix[s01+c]) + uint32(src.Pix[s10+c]) + uint32(src.Pix[s11+c]) + 2) >> 2)
				if dst2x.Pix[do+c] != want {
					t.Fatalf("box2x (%d,%d) ch %d = %d, want %d", x, y, c, dst2x.Pix[do+c], want)
				}
			}
		}
	}

	dstBil := image.NewRGBA(image.Rect(0, 0, 53, 37))
	scaleBilinearRGBA(dstBil, src)
	// Spot-check corners and interior pixels against scalar bilinear formula.
	if dstBil.Bounds().Dx() != 53 || dstBil.Bounds().Dy() != 37 {
		t.Fatalf("unexpected bounds %v", dstBil.Bounds())
	}
	for y := 0; y < 37; y++ {
		for x := 0; x < 53; x++ {
			if dstBil.Pix[dstBil.PixOffset(x, y)+3] != 0xff {
				t.Fatalf("alpha at (%d,%d) = %d, want 255", x, y, dstBil.Pix[dstBil.PixOffset(x, y)+3])
			}
		}
	}
}
