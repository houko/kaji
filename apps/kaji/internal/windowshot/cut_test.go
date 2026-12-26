package windowshot

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"testing"
)

// windowPNG draws a window at two pixels per point, where every pixel tells its place.
func windowPNG(t *testing.T, width, height int, at func(x, y int) color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width*2, height*2))
	for y := range height * 2 {
		for x := range width * 2 {
			img.SetNRGBA(x, y, at(x, y))
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func place(x, y int) color.NRGBA { return color.NRGBA{uint8(x), uint8(y), 7, 255} }

func TestCut(t *testing.T) {
	data := windowPNG(t, 100, 60, place)
	whole, err := Cut(data, 100, 60, nil, 1<<20)
	if err != nil || !bytes.Equal(whole.PNG, data) || whole.Width != 200 || whole.Height != 120 || whole.Scale != 2 || whole.Reduced {
		t.Fatalf("whole window = %dx%d at %g, reduced %v, %v", whole.Width, whole.Height, whole.Scale, whole.Reduced, err)
	}
	for name, c := range map[string]struct {
		region     Region
		x, y, w, h int
	}{
		"inside":               {Region{10, 20, 30, 15}, 20, 40, 60, 30},
		"between pixels":       {Region{10.25, 20.25, 1, 1}, 20, 40, 3, 3},
		"over the right edge":  {Region{90, 50, 500, 500}, 180, 100, 20, 20},
		"larger than anything": {Region{0, 0, 1e300, 1e300}, 0, 0, 200, 120},
	} {
		got, err := Cut(data, 100, 60, &c.region, 1<<20)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		img, err := png.Decode(bytes.NewReader(got.PNG))
		if err != nil {
			t.Fatal(err)
		}
		if got.Width != c.w || got.Height != c.h || img.Bounds().Dx() != c.w || got.Scale != 2 || got.Reduced {
			t.Errorf("%s: %dx%d at %g, want %dx%d at 2", name, got.Width, got.Height, got.Scale, c.w, c.h)
		}
		if first := color.NRGBAModel.Convert(img.At(0, 0)); first != place(c.x, c.y) {
			t.Errorf("%s: starts with %v, want the pixel at %d, %d", name, first, c.x, c.y)
		}
	}
	for name, region := range map[string]Region{"right of it": {100, 0, 5, 5}, "below it": {0, 60, 5, 5}} {
		if _, err := Cut(data, 100, 60, &region, 1<<20); err == nil {
			t.Errorf("cut a region %s", name)
		}
	}
	if _, err := Cut([]byte("not a picture"), 100, 60, nil, 1<<20); err == nil {
		t.Error("cut something that is no picture")
	}
}

func TestCutReducesALargePicture(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	data := windowPNG(t, 200, 100, func(int, int) color.NRGBA {
		return color.NRGBA{uint8(rng.Uint32()), uint8(rng.Uint32()), uint8(rng.Uint32()), 255}
	})
	const limit = 60_000
	if len(data) <= limit {
		t.Fatalf("the picture has only %d bytes", len(data))
	}
	got, err := Cut(data, 200, 100, nil, limit)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PNG) > limit || !got.Reduced || got.Scale >= 2 || max(got.Width-got.Height*2, got.Height*2-got.Width) > 1 {
		t.Errorf("%d bytes, %dx%d at %g, reduced %v", len(got.PNG), got.Width, got.Height, got.Scale, got.Reduced)
	}
	small, err := Cut(data, 200, 100, &Region{50, 50, 20, 20}, limit)
	if err != nil || small.Reduced || small.Scale != 2 {
		t.Errorf("a small part was reduced to %g: %v", small.Scale, err)
	}
}
