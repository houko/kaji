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
