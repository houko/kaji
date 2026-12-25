//go:build !js

package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"reflect"
	"strings"
	"testing"
	"time"
)

func join(t *testing.T, b *Board, name string) *Worker {
	t.Helper()
	w, err := b.Join("ag-"+name, name)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func queue(t *testing.T, w *Worker, strokes ...Stroke) <-chan struct{} {
	t.Helper()
	done, err := w.Queue(strokes...)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func isDone(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestAnyNumberOfPointersMoveAtOnce(t *testing.T) {
	for _, n := range []int{1, 7, 100} {
		b := NewBoard(1000, 1000)
		starts, colors := map[Point]bool{}, map[string]bool{}
		for i := range n {
			w := join(t, b, fmt.Sprint(i))
			starts[w.pos], colors[w.info.Color] = true, true
			y := float64(i*10 + 5)
			queue(t, w, Stroke{Color: "#0000ff", Width: 6, Points: []Point{{10, y}, {990, y}}})
			w.Leave()
		}
		if len(starts) != n || len(colors) != n {
			t.Errorf("%d pointers start at %d places in %d colors", n, len(starts), len(colors))
		}
		most := 0
		for _, here := b.Waiting(); here > 0; _, here = b.Waiting() {
			f := b.Step(Tick)
			drawing := 0
			for _, c := range f.Cursors {
				if c[3] == stateDraw {
					drawing++
				}
			}
			most = max(most, drawing)
			if f.T > 10_000 {
				t.Fatal("they do not finish")
			}
		}
		if most != n {
			t.Errorf("at most %d of %d pointers drew at the same time", most, n)
		}
		img := b.Image()
		for i := range n {
			if got := img.RGBAAt(500, i*10+5); got != (color.RGBA{0, 0, 255, 255}) {
				t.Errorf("row %d is %v", i, got)
			}
		}
	}
}

func TestStrokesOverTheEdgeAreCutOff(t *testing.T) {
	img := NewBoard(60, 40).Image()
	for _, p := range [][2]Point{{{0, 0}, {60, 0}}, {{60, 0}, {60, 40}}, {{60, 40}, {0, 40}}, {{0, 40}, {0, 0}}} {
		capsule(img, image.Black, p[0], p[1], 9)
	}
	black, white := color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}
	if img.RGBAAt(0, 0) != black || img.RGBAAt(59, 39) != black || img.RGBAAt(30, 5) != black || img.RGBAAt(30, 20) != white {
		t.Fatal("wrong pixels")
	}
}

func TestLayersOutrankTheOrderOfDrawing(t *testing.T) {
	b := NewBoard(100, 100)
	at := []Point{{20, 50}, {80, 50}}
	done := queue(t, join(t, b, "A"), Stroke{Color: "#00ff00", Width: 10, Layer: 3, Points: at}, Stroke{Color: "#000000", Width: 40, Points: at})
	for range 40 {
		b.Step(Tick)
	}
	if !isDone(done) {
		t.Fatal("not done")
	}
	img := b.Image()
	if img.RGBAAt(50, 50) != (color.RGBA{0, 255, 0, 255}) || img.RGBAAt(50, 65) != (color.RGBA{0, 0, 0, 255}) {
		t.Fatalf("%v %v", img.RGBAAt(50, 50), img.RGBAAt(50, 65))
	}
}

func TestLateViewerSeesTheSamePicture(t *testing.T) {
	b := NewBoard(400, 400)
	w := join(t, b, "A")
	early, stop := b.Watch()
	defer stop()
	queue(t, w, Stroke{Color: "#112233", Width: 4, Points: []Point{{10, 10}, {390, 390}, {10, 390}}}, Stroke{Color: "#112233", Width: 4, Points: []Point{{200, 10}}})
	for range 9 {
		b.Step(Tick)
	}
	late, stopLate := b.Watch()
	defer stopLate()
	for range 60 {
		b.Step(Tick)
	}
	collect := func(ch <-chan Frame) string {
		ink := map[int][]float64{}
		for len(ch) > 0 {
			for _, k := range (<-ch).Ink {
				ink[k.Line] = append(ink[k.Line], k.Points...)
			}
		}
		return fmt.Sprint(ink)
	}
	if a, z := collect(early), collect(late); a != z || len(a) < 20 {
		t.Fatalf("early %s\nlate  %s", a, z)
	}
	if f := b.Step(Tick); !f.Empty() {
		t.Fatalf("nothing changes, but %+v", f)
	}
}

func TestStopLiftsThePenAndLeaveFinishesFirst(t *testing.T) {
	b := NewBoard(1000, 1000)
	long := Stroke{Color: "#112233", Width: 4, Points: []Point{{0, 0}, {1000, 1000}}}
	stopped, leaver := join(t, b, "A"), join(t, b, "B")
	first, second := queue(t, stopped, long), queue(t, leaver, long)
	leaver.Leave()
	if _, err := leaver.Queue(long); !errors.Is(err, ErrLeft) {
		t.Fatal(err)
	}
	for range 25 {
		b.Step(Tick)
	}
	stopped.Stop()
	if !isDone(first) || isDone(second) {
		t.Fatal("the stopped one goes on, or the other does not")
	}
	if f := b.Step(Tick); len(f.Ink) != 1 {
		t.Fatalf("ink %+v", f.Ink)
	}
	for range 60 {
		b.Step(Tick)
	}
	if _, here := b.Waiting(); !isDone(second) || here != 1 {
		t.Fatalf("%d pointers are left", here)
	}
}

func TestBadStrokesAreRefused(t *testing.T) {
	w := join(t, NewBoard(100, 100), "A")
	for want, s := range map[string]Stroke{
		"color":  {Color: "red", Width: 1, Points: []Point{{1, 1}}},
		"width":  {Color: "#000000", Points: []Point{{1, 1}}},
		"layer":  {Color: "#000000", Width: 1, Layer: 10, Points: []Point{{1, 1}}},
		"points": {Color: "#000000", Width: 1},
	} {
		if _, err := w.Queue(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestSlowViewerIsDropped(t *testing.T) {
	b := NewBoard(4000, 100)
	slow, _ := b.Watch()
	queue(t, join(t, b, "A"), Stroke{Color: "#000000", Width: 1, Points: []Point{{0, 0}, {4000, 0}, {0, 0}}})
	for range viewerBacklog + 1 {
		b.Step(Tick)
	}
	n := 0
	for range slow {
		n++
	}
	if n != viewerBacklog {
		t.Fatalf("%d frames", n)
	}
}

type memory map[string][]byte

func (m memory) SaveCanvas(id string, data []byte) error { m[id] = data; return nil }
func (m memory) LoadCanvas(id string) ([]byte, error)    { return m[id], nil }

func TestBoardsKeepTheirPictures(t *testing.T) {
	st := memory{}
	boards := NewBoards(st)
	if _, err := boards.Get("lead"); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	if err := boards.Open("lead", 10, 10, false); err == nil {
		t.Fatal("a tiny canvas opened")
	}
	if err := boards.Open("lead", 0, 0, false); err != nil {
		t.Fatal(err)
	}
	w, err := boards.Painter("lead", "ag-1", "Sky")
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := boards.Painter("lead", "ag-1", "Sky"); again != w {
		t.Fatal("a painter got two pointers")
	}
	queue(t, w, Stroke{Color: "#aabbcc", Width: 9, Points: []Point{{640, 700}, {700, 650}}})
	boards.Leave("lead", "ag-1")
	b, _ := boards.Get("lead")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		boards.mu.Lock()
		running := boards.open["lead"].running
		boards.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the clock never stops")
		}
	}

	// Another daemon has the same picture, and a second swarm goes on with it.
	next := NewBoards(st)
	got, err := next.Get("lead")
	if err != nil || !reflect.DeepEqual(got.Whole(), b.Whole()) || got.Image().RGBAAt(640, 700) != (color.RGBA{0xaa, 0xbb, 0xcc, 255}) {
		t.Fatalf("%v\n%+v\n%+v", err, got.Whole(), b.Whole())
	}
	if err := next.Open("lead", 0, 0, false); err != nil || len(got.Whole().Lines) != 1 {
		t.Fatalf("%v: the picture is gone", err)
	}
	if w, err := next.Painter("lead", "ag-2", "Sea"); err != nil || w.info.ID != 1 {
		t.Fatalf("%v %+v", err, w)
	}
	frames, stop := got.Watch()
	defer stop()
	<-frames
	if err := next.Open("lead", 500, 400, true); err != nil {
		t.Fatal(err)
	}
	if f := <-frames; f.Width != 500 || len(f.Lines) != 0 || len(f.Workers) != 1 || f.Workers[0].Name != "Sea" || f.Workers[0].ID != 0 {
		t.Fatalf("after clearing: %+v", f)
	}
	next.Forget("lead")
	var f Frame
	if err := json.Unmarshal(st["lead"], &f); err != nil || f.Width != 500 {
		t.Fatalf("%v %+v", err, f)
	}
}
