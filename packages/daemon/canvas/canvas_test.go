//go:build !js

package canvas

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// start runs fn as a worker's own goroutine and returns once its call is queued.
func start(t *testing.T, w *Worker, fn func() error) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	for range 2000 {
		w.b.mu.Lock()
		n := len(w.jobs)
		w.b.mu.Unlock()
		if n > 0 {
			return done
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the call was not queued")
	return nil
}

func join(t *testing.T, b *Board, name string) *Worker {
	t.Helper()
	w, err := b.Join(name, "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestThirtyPointersMoveAtOnce(t *testing.T) {
	b := NewBoard(1000, 600)
	frames, stop := b.Watch()
	defer stop()
	<-frames
	var wg sync.WaitGroup
	for i := range 30 {
		w := join(t, b, fmt.Sprint("W", i))
		wg.Go(func() {
			y := float64(i*20 + 5)
			if err := w.Draw(context.Background(), Stroke{Color: "#0000ff", Width: 6, Points: []Point{{10, y}, {990, y}}}); err != nil {
				t.Error(err)
			}
			w.Leave()
		})
	}
	for idle := 1; idle > 0; idle, _ = b.Waiting() {
		time.Sleep(time.Millisecond)
	}
	most := 0
	for here := 30; here > 0; _, here = b.Waiting() {
		f := b.Step(Tick)
		<-frames
		drawing := 0
		for _, c := range f.Cursors {
			if c[3] == stateDraw {
				drawing++
			}
		}
		most = max(most, drawing)
		if f.T > 20_000 {
			t.Fatal("they do not finish")
		}
		if idle, _ := b.Waiting(); idle > 0 {
			time.Sleep(time.Millisecond) // let finished ones leave
		}
	}
	wg.Wait()
	if most != 30 {
		t.Fatalf("at most %d pointers drew at the same time", most)
	}
	img := b.Image()
	for i := range 30 {
		if got := img.RGBAAt(500, i*20+5); got != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("row %d is %v", i, got)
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
	w := join(t, b, "A")
	at := []Point{{20, 50}, {80, 50}}
	done := start(t, w, func() error {
		return w.Draw(context.Background(), Stroke{Color: "#00ff00", Width: 10, Layer: 3, Points: at}, Stroke{Color: "#000000", Width: 40, Points: at})
	})
	for range 40 {
		b.Step(Tick)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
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
	start(t, w, func() error {
		return w.Draw(context.Background(), Stroke{Color: "#112233", Width: 4, Points: []Point{{10, 10}, {390, 390}, {10, 390}}}, Stroke{Color: "#112233", Width: 4, Points: []Point{{200, 10}}})
	})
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
}

func TestCancelLiftsThePen(t *testing.T) {
	b := NewBoard(1000, 1000)
	w := join(t, b, "A")
	ctx, cancel := context.WithCancel(context.Background())
	done := start(t, w, func() error {
		return w.Draw(ctx, Stroke{Color: "#112233", Width: 4, Points: []Point{{0, 0}, {1000, 1000}}})
	})
	for range 20 {
		b.Step(Tick)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if f := b.Step(Tick); len(f.Ink) != 0 {
		t.Fatalf("still drawing: %+v", f.Ink)
	}
	w.Leave()
	if err := w.Draw(context.Background(), Stroke{Color: "#112233", Width: 4, Points: []Point{{1, 1}}}); !errors.Is(err, ErrLeft) {
		t.Fatal(err)
	}
}

func TestBadStrokesAreRefused(t *testing.T) {
	b := NewBoard(100, 100)
	w := join(t, b, "A")
	for want, s := range map[string]Stroke{
		"color":  {Color: "red", Width: 1, Points: []Point{{1, 1}}},
		"width":  {Color: "#000000", Points: []Point{{1, 1}}},
		"layer":  {Color: "#000000", Width: 1, Layer: 10, Points: []Point{{1, 1}}},
		"points": {Color: "#000000", Width: 1},
	} {
		if err := w.Draw(context.Background(), s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestSlowViewerIsDroppedAndTheEventStreamStartsWithThePicture(t *testing.T) {
	b := NewBoard(100, 100)
	join(t, b, "</script>")
	slow, _ := b.Watch()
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

	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	go b.Step(Tick)
	text, err := bufio.NewReader(res.Body).ReadString('\n')
	var f Frame
	if err != nil || json.Unmarshal([]byte(strings.TrimPrefix(text, "data: ")), &f) != nil || f.Width != 100 || len(f.Workers) != 1 {
		t.Fatalf("%q %v", text, err)
	}

	page, err := ReplayPage([]Frame{f})
	if err != nil || bytes.Contains(page, replaySlot) || bytes.Count(page, []byte("</script>")) != 1 {
		t.Fatalf("replay page is broken: %v", err)
	}
}
