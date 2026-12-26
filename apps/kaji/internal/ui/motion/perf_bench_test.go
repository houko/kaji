package motion

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func BenchmarkArtwork(b *testing.B) {
	names := []string{"mira", "ken", "luna", "scout", "pilot", "maker", "ceo"}
	_ = Artwork("mira")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, name := range names {
			_ = Artwork(name)
		}
	}
}

func BenchmarkSkyDraw(b *testing.B) {
	node := Sky(Gilt).(ornament).art.(core.Canvas)
	d := core.NewDrawing(nil)
	size := core.Size{Width: 1280, Height: 800}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.Reset()
		node.Draw(d, size)
	}
}

func BenchmarkCrestDraw(b *testing.B) {
	node := Crest(nil, 64, func() bool { return true }).(ornament).art.(core.View).Children[0].(core.Canvas)
	d := core.NewDrawing(nil)
	size := core.Size{Width: 64, Height: 64}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.Reset()
		node.Draw(d, size)
	}
}

func BenchmarkDialDraw(b *testing.B) {
	d := core.NewDrawing(nil)
	size := core.Size{Width: 320, Height: 320}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.Reset()
		drawDial(d, size)
	}
}

func TestMotionOrnamentsEmitOps(t *testing.T) {
	cases := []struct {
		name string
		draw func(*core.Drawing, core.Size)
		size core.Size
	}{
		{"sky", Sky(Gilt).(ornament).art.(core.Canvas).Draw, core.Size{Width: 1280, Height: 800}},
		{"crest", Crest(nil, 64, func() bool { return true }).(ornament).art.(core.View).Children[0].(core.Canvas).Draw, core.Size{Width: 64, Height: 64}},
		{"dial", drawDial, core.Size{Width: 320, Height: 320}},
	}
	d := core.NewDrawing(nil)
	for _, tc := range cases {
		d.Reset()
		tc.draw(d, tc.size)
		if len(d.Ops) == 0 {
			t.Errorf("%s emitted 0 ops", tc.name)
		}
	}
}

// The star chart behind text keeps out of the lines: it draws the stars and none of the over 100 steps of the rings and diamonds.
func TestQuietSkyIsStarsAlone(t *testing.T) {
	steps := func(n core.Node) int {
		d := core.NewDrawing(nil)
		n.(ornament).art.(core.Canvas).Draw(d, core.Size{Width: 244, Height: 800})
		return len(d.Ops)
	}
	if quiet, full := steps(QuietSky(Gilt)), steps(Sky(Gilt)); quiet == 0 || quiet > full-100 {
		t.Fatalf("the quiet chart draws %d steps, the full one %d", quiet, full)
	}
}
