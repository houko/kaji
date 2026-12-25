//go:build !js

package canvas

import (
	"fmt"
	"testing"
)

func buildPopulatedBoard(tb testing.TB, workers, strokesPerWorker, ptsPerStroke int) *Board {
	tb.Helper()
	b := NewBoard(1000, 800)
	for i := range workers {
		w, err := b.Join(fmt.Sprintf("se-%d", i), fmt.Sprintf("Painter-%d", i))
		if err != nil {
			tb.Fatal(err)
		}
		var strokes []Stroke
		for s := range strokesPerWorker {
			pts := make([]Point, ptsPerStroke)
			for p := range pts {
				pts[p] = Point{
					float64((i*37+s*53+p*23)%980 + 10),
					float64((i*29+s*41+p*19)%780 + 10),
				}
			}
			strokes = append(strokes, Stroke{
				Color:  fmt.Sprintf("#%02x%02x%02x", (i*40)%255, (s*70)%255, 180),
				Width:  float64(3 + (s % 8)),
				Layer:  s % 5,
				Points: pts,
			})
		}
		if _, err := w.Queue(strokes...); err != nil {
			tb.Fatal(err)
		}
	}
	return b
}

func BenchmarkBoardStep(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		b.StopTimer()
		board := buildPopulatedBoard(b, 32, 2, 10)
		b.StartTimer()
		for range 20 {
			_ = board.Step(Tick)
		}
	}
}

func BenchmarkBoardImage(b *testing.B) {
	board := buildPopulatedBoard(b, 20, 2, 12)
	for range 80 {
		board.Step(Tick)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		img := board.Image()
		if img == nil {
			b.Fatal("nil image")
		}
	}
}

func BenchmarkBoardWhole(b *testing.B) {
	board := buildPopulatedBoard(b, 32, 3, 15)
	for range 120 {
		board.Step(Tick)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		f := board.Whole()
		if len(f.Lines) == 0 {
			b.Fatal("empty frame")
		}
	}
}

func BenchmarkBoardCheckStrokes(b *testing.B) {
	board := NewBoard(1280, 720)
	strokes := make([]Stroke, 64)
	for i := range strokes {
		pts := make([]Point, 20)
		for j := range pts {
			pts[j] = Point{float64(i*15 + j*5), float64(j*20 + i*3)}
		}
		strokes[i] = Stroke{Color: "#33aa88", Width: 5, Layer: i % 5, Points: pts}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, err := board.check(strokes)
		if err != nil || len(out) != len(strokes) {
			b.Fatal(err)
		}
	}
}

func TestRestoreDenseAndSparseParity(t *testing.T) {
	board := buildPopulatedBoard(t, 8, 2, 30)
	for range 120 {
		board.Step(Tick)
	}
	whole := board.Whole()
	restored := restore(whole)
	got := restored.Whole()
	if len(got.Lines) != len(whole.Lines) || len(got.Ink) != len(whole.Ink) {
		t.Fatalf("dense restore mismatch: lines=%d/%d ink=%d/%d", len(got.Lines), len(whole.Lines), len(got.Ink), len(whole.Ink))
	}
	// Sparse IDs test.
	sparse := whole
	sparse.Lines = append([]Line(nil), whole.Lines...)
	sparse.Ink = append([]Ink(nil), whole.Ink...)
	for i := range sparse.Lines {
		sparse.Lines[i].ID = i*10 + 5
	}
	for i := range sparse.Ink {
		sparse.Ink[i].Line = sparse.Ink[i].Line*10 + 5
	}
	restoredSparse := restore(sparse)
	if len(restoredSparse.lines) != len(whole.Lines) {
		t.Fatalf("sparse restore lines=%d want=%d", len(restoredSparse.lines), len(whole.Lines))
	}
}
