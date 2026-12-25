package city

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func BenchmarkBuildCityDay(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		scene, err := build(false)
		if err != nil {
			b.Fatal(err)
		}
		_ = scene
	}
}

func BenchmarkBuildCityNight(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		scene, err := build(true)
		if err != nil {
			b.Fatal(err)
		}
		_ = scene
	}
}

func BenchmarkCityAnimate(b *testing.B) {
	scene, err := build(false)
	if err != nil {
		b.Fatal(err)
	}
	camPos := vec{X: -5.4, Z: 5.45}
	var t float32
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		t += 1.0 / 30
		animate(scene, t, camPos)
	}
}

func BenchmarkCityOrbitsDraw(b *testing.B) {
	g := newRound(sky)
	w := arrival(sky)
	w.pos = sky.local(0, 0, -1.65)
	cam := cameraView{pos: w.pos, yaw: w.yaw, tilt: w.tilt, width: 1280, height: 800}
	canvas := g.orbits(cam).(core.Canvas)
	d := core.NewDrawing(nil)
	size := core.Size{Width: 1280, Height: 800}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.Reset()
		canvas.Draw(d, size)
	}
}

func BenchmarkCityWalkStep(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		w := arrival(garden)
		w.visit(sky, true)
		for i := 0; i < 120 && len(w.route) > 0; i++ {
			w.step(1.0/30, 0, 0, false)
		}
	}
}
