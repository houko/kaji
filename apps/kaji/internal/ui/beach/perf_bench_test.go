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

func TestSandStrandCacheParity(t *testing.T) {
	w := walk{}
	w.aim(0, 7.4)
	w.pos = w.target
	w.look(0.15, 0.05)

	lastSandStrand.Store(nil)
	d1 := core.NewDrawing(nil)
	draw(d1, 1280, 800, w, 1.25, false)

	// Second call hits the sand strand cache; output ops must be identical.
	d2 := core.NewDrawing(nil)
	draw(d2, 1280, 800, w, 1.25, false)

	if len(d1.Ops) != len(d2.Ops) {
		t.Fatalf("op count mismatch: cold=%d cached=%d", len(d1.Ops), len(d2.Ops))
	}
	for i := range d1.Ops {
		a, b := d1.Ops[i], d2.Ops[i]
		if a.Kind != b.Kind || a.X != b.X || a.Y != b.Y || a.X1 != b.X1 || a.Y1 != b.Y1 || a.Color != b.Color {
			t.Fatalf("op[%d] mismatch: cold=%+v cached=%+v", i, a, b)
		}
	}
}
