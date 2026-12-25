package beach

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func BenchmarkBeachDrawFrame(b *testing.B) {
	w := walk{}
	w.aim(0, 7.4)
	w.pos = w.target
	w.look(0.15, 0.05)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		d := core.NewDrawing(nil)
		draw(d, 1280, 800, w, float32(i)*0.033, false)
	}
}

func BenchmarkBeachDrawFramePooled(b *testing.B) {
	w := walk{}
	w.aim(0, 7.4)
	w.pos = w.target
	w.look(0.15, 0.05)
	d := core.NewDrawing(nil)
	draw(d, 1280, 800, w, 0, false)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		d.Reset()
		draw(d, 1280, 800, w, float32(i)*0.033, false)
	}
}
