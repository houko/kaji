package markup

import (
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func buildBenchMarks() []Mark {
	marks := make([]Mark, 0, 32)
	for i := range 8 {
		off := core.Points(i * 40)
		marks = append(marks, Begin(Box, core.Point{X: 10 + off, Y: 20}).To(core.Point{X: 180 + off, Y: 140}, 3))
		marks = append(marks, Begin(Arrow, core.Point{X: 20 + off, Y: 30}).To(core.Point{X: 220 + off, Y: 190}, 3))
		pen := Begin(Pen, core.Point{X: 10 + off, Y: 50})
		for j := 1; j <= 80; j++ {
			pen = pen.To(core.Point{X: 10 + off + core.Points(j*3), Y: 50 + core.Points((j%7)*4)}, 3)
		}
		marks = append(marks, pen)
		marks = append(marks, Begin(Note, core.Point{X: 30 + off, Y: 60}).To(core.Point{X: 140 + off, Y: 160}, 3))
	}
	return marks
}

func BenchmarkPenStroke200(b *testing.B) {
	const unit = float32(3)
	pts := make([]core.Point, 200)
	for i := range pts {
		pts[i] = core.Point{X: core.Points(i * 4), Y: core.Points((i % 13) * 3)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink Mark
	for range b.N {
		m := Begin(Pen, pts[0])
		for _, p := range pts[1:] {
			m = m.To(p, unit)
		}
		sink = m
	}
	if len(sink.Points) < 100 {
		b.Fatalf("unexpected points %d", len(sink.Points))
	}
}

func BenchmarkSheetEditUndoRedo(b *testing.B) {
	box := Begin(Box, core.Point{X: 10, Y: 10}).To(core.Point{X: 100, Y: 80}, 3)
	note := Begin(Note, core.Point{X: 20, Y: 20})
	b.ReportAllocs()
	b.ResetTimer()
	var sink Sheet
	for range b.N {
		var s Sheet
		var lastNote int
		for i := range 50 {
			if i%5 == 0 {
				s, lastNote = s.Add(note)
				s = s.SetText(lastNote, "Check alignment on this region")
			} else {
				s, _ = s.Add(box)
			}
		}
		for range 20 {
			s = s.Undo()
		}
		for range 15 {
			s = s.Redo()
		}
		s = s.Remove(lastNote)
		sink = s
	}
	if sink.Empty() {
		b.Fatal("unexpected empty sheet")
	}
}

func BenchmarkSheetPrompt(b *testing.B) {
	var s Sheet
	for i := range 40 {
		if i%3 == 0 {
			var id int
			s, id = s.Add(Begin(Note, core.Point{X: core.Points(i * 5), Y: 10}))
			if i%6 == 0 {
				s = s.SetText(id, "  Check   padding\n\tand   contrast  #"+strconv.Itoa(i)+"  ")
			}
		} else {
			s, _ = s.Add(Begin(Box, core.Point{X: 10, Y: 10}).To(core.Point{X: 50, Y: 50}, 2))
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		sink = s.Prompt("screenshot.png")
	}
	if sink == "" {
		b.Fatal("unexpected empty prompt")
	}
}

func BenchmarkDrawMixed(b *testing.B) {
	marks := buildBenchMarks()
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for range b.N {
		var d core.Drawing
		Draw(&d, marks, 3)
		sink = len(d.Ops)
	}
	if sink == 0 {
		b.Fatal("unexpected zero ops")
	}
}

func BenchmarkMarkDrawn(b *testing.B) {
	pen := Begin(Pen, core.Point{X: 10, Y: 10})
	for i := 1; i <= 200; i++ {
		pen = pen.To(core.Point{X: 10 + core.Points(i%5), Y: 10 + core.Points(i%4)}, 3)
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for range b.N {
		sink = pen.Drawn(3)
	}
	if sink {
		b.Fatal("unexpected drawn")
	}
}
