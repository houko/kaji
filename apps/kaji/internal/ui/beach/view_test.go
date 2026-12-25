package beach

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestWalkingBoundsAndArrival(t *testing.T) {
	w := walk{pos: point{Y: 2.6, Z: 7.4}}
	w.aim(100, -30)
	if w.target != (point{X: 12, Y: 2.6, Z: 4.2}) {
		t.Fatal(w.target)
	}
	for range 100 {
		w.step(1.0/30, 0, 0, false)
	}
	if w.pos != w.target {
		t.Fatal("camera did not arrive", w)
	}
	w.aim(-18, 12)
	w.step(1.0/30, 0, 0, true)
	if w.pos != (point{X: -12, Y: 2.6, Z: 9.6}) {
		t.Fatal("reduced motion should snap to the west end", w)
	}
	w.step(.1, 1, -1, false)
	if w.pos.X <= -12 || w.pos.Z >= 9.6 || w.pos.Y != 2.6 {
		t.Fatal("directional input did not move along the beach", w)
	}
}

func TestGroundPicking(t *testing.T) {
	for _, size := range [][2]float32{{1440, 960}, {390, 844}} {
		width, height := size[0], size[1]
		pos := point{X: 2, Y: 2.6, Z: 7.4}
		w := walk{pos: pos, target: pos}
		w.tap(width/2, 10, width, height)
		if w.target != pos {
			t.Fatal("sky tap moved the camera")
		}
		tap, _, visible := w.camera(width, height).WorldToScreen(point{X: 2.6, Z: 1}, width, height)
		if !visible {
			t.Fatal("expected ground in view")
		}
		w.tap(tap.X, tap.Y, width, height)
		if math.Abs(float64(w.target.X-2.6)) > .001 || math.Abs(float64(w.target.Z-5)) > .001 {
			t.Fatalf("screen ray pointed at %v", w.target)
		}
	}
}

func TestLookAndMove(t *testing.T) {
	w := walk{pos: point{Y: 2.6, Z: 7.4}}
	w.look(2, -1)
	if w.yaw != .6 || w.tilt != -.12 {
		t.Fatal("camera outside view limits", w)
	}
	w.step(.1, 0, -1, false)
	if w.pos.X <= 0 || w.pos.Z >= 7.4 {
		t.Fatal("forward ignored heading", w)
	}
	here := w.pos
	w.step(.1, 0, 0, false)
	if w.pos != here {
		t.Fatal("kept walking on key release", w)
	}
	for _, size := range [][2]float32{{390, 844}, {1440, 960}} {
		width, height := size[0], size[1]
		cam := w.camera(width, height)
		s := shore{matrix: cam.ViewProj(), w: width, h: height}
		for _, p := range []point{{X: 3, Y: 1, Z: 0}, {X: -10, Z: -7}, {X: 8, Y: 2, Z: -1}} {
			want, _, _ := cam.WorldToScreen(p, width, height)
			got := s.project(p.X, p.Y, p.Z)
			if got.Sub(want).Len() > .01 {
				t.Fatalf("projection mismatch %v, want %v", got, want)
			}
		}
	}
}

func TestDrawFrameOpsBudget(t *testing.T) {
	for _, tc := range []struct {
		name      string
		x, yaw    float32
		w, h      float32
		dusk      bool
	}{
		{"center-day", 0, 0.15, 1280, 800, false},
		{"center-dusk", 0, 0.15, 1280, 800, true},
		{"west-pier", -10, -0.2, 1280, 800, false},
		{"east-huts", 10, 0.2, 1280, 800, false},
		{"phone", 0, 0, 390, 844, false},
	} {
		w := walk{}
		w.aim(tc.x, 7.4)
		w.pos = w.target
		w.look(tc.yaw, 0.05)
		d := core.NewDrawing(nil)
		draw(d, tc.w, tc.h, w, 1.5, tc.dusk)
		t.Logf("%s: len(Ops)=%d cap(Ops)=%d", tc.name, len(d.Ops), cap(d.Ops))
		if len(d.Ops) == 0 {
			t.Fatalf("%s: expected non-empty drawing", tc.name)
		}
	}
}

func TestSeaTrigIdentityParity(t *testing.T) {
	for _, tm := range []float32{0, 0.75, 2.34, 15.9} {
		s87t, c87t := math.Sincos(float64(.87 * tm))
		sin87t, cos87t := float32(s87t), float32(c87t)
		s2t, c2t := math.Sincos(float64(2 * tm))
		sin2t, cos2t := float32(s2t), float32(c2t)
		for i := range 155 {
			f := float32(i)
			got1 := sin87t*seaRippleCosF[i] + cos87t*seaRippleSinF[i]
			want1 := sin(.87*tm + f)
			if math.Abs(float64(got1-want1)) > 1e-5 {
				t.Fatalf("ripple sin87 mismatch at t=%v i=%d: got=%v want=%v", tm, i, got1, want1)
			}
			got2 := sin2t*seaRippleCosF[i] + cos2t*seaRippleSinF[i]
			want2 := sin(2*tm + f)
			if math.Abs(float64(got2-want2)) > 1e-5 {
				t.Fatalf("ripple sin2 mismatch at t=%v i=%d: got=%v want=%v", tm, i, got2, want2)
			}
		}
		sT, cT := math.Sincos(float64(tm))
		sinT, cosT := float32(sT), float32(cT)
		s63t, c63t := math.Sincos(float64(.63 * tm))
		sin63t, cos63t := float32(s63t), float32(c63t)
		s18t, c18t := math.Sincos(float64(1.8 * tm))
		sin18t, cos18t := float32(s18t), float32(c18t)
		for i := range 74 {
			f := float32(i)
			checks := [][2]float32{
				{sparkleSin5F[i]*cosT + sparkleCos5F[i]*sinT, sin(5*f + tm)},
				{sparkleSin16F[i]*cos63t + sparkleCos16F[i]*sin63t, sin(16*f + .63*tm)},
				{sin18t*sparkleCosF[i] + cos18t*sparkleSinF[i], sin(1.8*tm + f)},
				{sparkleCosF[i]*cos2t - sparkleSinF[i]*sin2t, cos(f + tm*2)},
			}
			for ci, pair := range checks {
				if math.Abs(float64(pair[0]-pair[1])) > 1e-4 {
					t.Fatalf("sparkle check %d mismatch at t=%v i=%d: got=%v want=%v", ci, tm, i, pair[0], pair[1])
				}
			}
		}
	}
}
