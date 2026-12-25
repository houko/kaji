package state

import (
	"math"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCanvasPictureGlidesBetweenFrames(t *testing.T) {
	var p CanvasPicture
	start := time.UnixMilli(1_000_000)
	at := func(ms int) time.Time { return start.Add(time.Duration(ms)*time.Millisecond + canvasDelay) }
	near := func(what string, got, want float32) {
		t.Helper()
		if math.Abs(float64(got-want)) > .01 {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	const drawing = protocol.CanvasPointerDrawing
	p.Push(protocol.CanvasFrame{T: 5000, Width: 800, Height: 600,
		Workers: []protocol.CanvasWorker{{ID: 0, Name: "A", Color: "#ff0000"}, {ID: 1, Name: "B", Color: "#00ff00"}},
		Lines:   []protocol.CanvasLine{{ID: 0, Worker: 0, Color: "#123456", Width: 4, Layer: 1}},
		Ink:     []protocol.CanvasInk{{Line: 0, Points: []float64{100, 100}}},
		Cursors: [][4]float64{{0, 100, 100, drawing}, {1, 10, 10, 0}}}, start)
	if !p.Settled() || p.Width != 800 || len(p.Layers[1]) != 1 {
		t.Fatalf("%+v", p)
	}
	// The second frame arrives late, which the delay hides.
	p.Push(protocol.CanvasFrame{T: 5050, Ink: []protocol.CanvasInk{{Line: 0, Points: []float64{150, 100}}}, Cursors: [][4]float64{{0, 150, 100, drawing}}}, start.Add(110*time.Millisecond))
	if inked, _ := p.Step(at(25)); inked {
		t.Error("ink came before its time")
	}
	near("halfway", p.Pointers[0].X, 125)
	near("the other rests", p.Pointers[1].X, 10)
	if l, from, ok := p.Tip(p.Pointers[0]); !ok || l != p.Layers[1][0] || from != [2]float32{100, 100} {
		t.Errorf("no line up to the pointer: %v %v", from, ok)
	}
	if inked, _ := p.Step(at(60)); !inked || !p.Settled() || len(p.Layers[1][0].Points) != 2 {
		t.Error("the second frame is not in")
	}
	near("there", p.Pointers[0].X, 150)

	// After a pause a pointer does not creep, it sets off a tick before it arrives.
	p.Push(protocol.CanvasFrame{T: 6000, Cursors: [][4]float64{{1, 60, 10, 1}}}, start.Add(time.Second))
	p.Step(at(900))
	near("still resting", p.Pointers[1].X, 10)
	p.Step(at(975))
	near("on its way", p.Pointers[1].X, 35)

	// Something in front of the line: its tip would cover it.
	p.Push(protocol.CanvasFrame{T: 6050, Workers: []protocol.CanvasWorker{{ID: 1, Name: "B", Color: "#00ff00", Gone: true}}, Lines: []protocol.CanvasLine{{ID: 1, Worker: 1, Color: "#000000", Width: 4, Layer: 2}}}, start.Add(1050*time.Millisecond))
	if _, joined := p.Step(at(1060)); !joined || !p.Pointers[1].Gone {
		t.Error("B is still here")
	}
	if _, _, ok := p.Tip(p.Pointers[0]); ok {
		t.Error("the tip covers a higher layer")
	}

	// The canvas stood still for a minute, then goes on: frames play at once again.
	p.Push(protocol.CanvasFrame{T: 6100, Cursors: [][4]float64{{0, 200, 100, 1}}}, start.Add(time.Minute))
	p.Step(start.Add(time.Minute + canvasDelay))
	near("after the pause", p.Pointers[0].X, 200)

	// A whole picture replaces everything.
	p.Push(protocol.CanvasFrame{T: 9000, Width: 300, Height: 300}, start.Add(2*time.Minute))
	if len(p.Pointers) != 0 || len(p.Layers[1]) != 0 || p.Width != 300 {
		t.Fatalf("%+v", p)
	}
}
