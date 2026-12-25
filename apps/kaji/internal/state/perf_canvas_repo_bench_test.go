package state

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkCanvasPictureStepAndTip(b *testing.B) {
	const workers = 64
	start := time.UnixMilli(1_000_000)
	initWorkers := make([]protocol.CanvasWorker, workers)
	initLines := make([]protocol.CanvasLine, workers)
	initInk := make([]protocol.CanvasInk, workers)
	initCursors := make([][4]float64, workers)
	for i := range workers {
		initWorkers[i] = protocol.CanvasWorker{ID: i, Name: fmt.Sprintf("P%d", i), Color: "#3366aa"}
		initLines[i] = protocol.CanvasLine{ID: i, Worker: i, Color: "#ff5500", Width: 4, Layer: i % 4}
		initInk[i] = protocol.CanvasInk{Line: i, Points: []float64{float64(i * 10), 10, float64(i*10 + 5), 20}}
		initCursors[i] = [4]float64{float64(i), float64(i*10 + 5), 20, protocol.CanvasPointerDrawing}
	}
	initFrame := protocol.CanvasFrame{T: 5000, Width: 1280, Height: 720, Workers: initWorkers, Lines: initLines, Ink: initInk, Cursors: initCursors}

	stepFrames := make([]protocol.CanvasFrame, 20)
	for s := range stepFrames {
		ink := make([]protocol.CanvasInk, workers)
		cursors := make([][4]float64, workers)
		for i := range workers {
			x := float64(i*10 + 10 + s*4)
			y := float64(25 + s*5)
			ink[i] = protocol.CanvasInk{Line: i, Points: []float64{x, y, x + 2, y + 2}}
			cursors[i] = [4]float64{float64(i), x + 2, y + 2, protocol.CanvasPointerDrawing}
		}
		stepFrames[s] = protocol.CanvasFrame{T: int64(5050 + s*50), Ink: ink, Cursors: cursors}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var p CanvasPicture
		p.Push(initFrame, start)
		for s, sf := range stepFrames {
			t := start.Add(time.Duration(s+1) * 50 * time.Millisecond)
			p.Push(sf, t)
			// Simulate 3 display frames (60fps) per 50ms daemon tick
			for f := range 3 {
				now := t.Add(canvasDelay - 34*time.Millisecond + time.Duration(f)*17*time.Millisecond)
				p.Step(now)
				for _, ptr := range p.Pointers {
					_, _, _ = p.Tip(ptr)
				}
			}
		}
	}
}
