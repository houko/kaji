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
