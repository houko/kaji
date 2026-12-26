package modelview

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func BenchmarkOrbitCamera(b *testing.B) {
	m := &model{center: math3d.Vec3{X: 3, Y: -2, Z: 8}, radius: 2.5}
	o := home()
	aspects := []float32{0.45, 1.0, 1.78}
	b.ReportAllocs()
	b.ResetTimer()
	var sink *scene3d.Camera
	for range b.N {
		for _, a := range aspects {
			o.drag(1.5, -0.5)
			sink = o.camera(m, a)
		}
	}
	if sink == nil {
		b.Fatal("nil camera")
	}
}

func TestFormatZoom(t *testing.T) {
	for _, z := range []float32{0, 0.2, 0.333, 0.8, 1.0, 1.25, 2.5, 8.0, 12.5} {
		want := fmt.Sprintf("%.0f%%", z*100)
		if got := formatZoom(z); got != want {
			t.Errorf("formatZoom(%v) = %q, want %q", z, got, want)
		}
	}
}

func BenchmarkZoomLabel(b *testing.B) {
	zooms := []float32{0.2, 0.8, 1.0, 1.25, 2.5, 8.0}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, z := range zooms {
			sink = formatZoom(z)
		}
	}
	if sink == "" {
		b.Fatal("empty label")
	}
}
