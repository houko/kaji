//go:build !js

// Package canvas is a picture that many sessions paint at once, each with a pointer of its own. The operating system has one pointer; a board has one per worker, moves them all on one clock and streams them to viewers. See docs/design/swarm.md.
package canvas

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// Tick is how often pointers move and viewers get a frame. Viewers interpolate between frames.
	Tick = 50 * time.Millisecond

	drawSpeed  = 650.0  // pixels per second with the pen down
	hoverSpeed = 1300.0 // and with it up

	// MaxWorkers is above the workers of one swarm, since the pointers of finished painters may still be drawing.
	MaxWorkers = 128
	MaxLayer   = 9
	maxStrokes = 128
	maxPoints  = 4000
	maxWidth   = 200
	// viewerBacklog is how many frames a viewer may fall behind before it is dropped; it reconnects and gets the whole picture.
	viewerBacklog = 100
)

const (
	stateIdle  = protocol.CanvasPointerIdle
	stateHover = protocol.CanvasPointerMoving
	stateDraw  = protocol.CanvasPointerDrawing
)

type (
	Point      = protocol.CanvasPoint
	Stroke     = protocol.CanvasStroke
	WorkerInfo = protocol.CanvasWorker
	Line       = protocol.CanvasLine
	Ink        = protocol.CanvasInk
	Frame      = protocol.CanvasFrame
)

type line struct {
	Line
	points []Point
}

type job struct {
	strokes []Stroke
	// leave takes the pointer off the board, after what it still had to draw.
	leave bool
	done  chan struct{}
}

// Worker holds one pointer.
type Worker struct {
	b     *Board
	info  WorkerInfo
	pos   Point
	state int
	jobs  []*job
	// stroke and point are the place in the first job; pen is the line being drawn.
	stroke, point int
	pen           *line
}

// Board is one picture and the pointers on it.
type Board struct {
	mu            sync.Mutex
	width, height int
	clock         time.Duration
	workers       []*Worker
	lines         []*line
	joined        []WorkerInfo // joined or left since the last frame
	viewers       map[chan Frame]bool
}

func NewBoard(width, height int) *Board {
	return &Board{width: width, height: height, viewers: map[chan Frame]bool{}}
}

// Size is the size of the picture in pixels.
func (b *Board) Size() (width, height int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.width, b.height
}

// Clear empties the picture and gives it a new size. Pointers that are on the board stay, but drop what they were drawing; those that left are forgotten.
func (b *Board) Clear(width, height int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.width, b.height, b.lines = width, height, nil
	for _, w := range b.workers {
		w.dropJobs()
		w.pos = Point{min(w.pos[0], float64(width)), min(w.pos[1], float64(height))}
	}
	b.workers = slices.DeleteFunc(b.workers, func(w *Worker) bool { return w.info.Gone })
	for i, w := range b.workers {
		w.info.ID = i
	}
	b.joined = nil
	b.send(b.whole())
}

// Join puts a pointer on the board, for the session sessionID.
func (b *Board) Join(sessionID, name string) (*Worker, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	here := 0
	for _, w := range b.workers {
		if !w.info.Gone {
			here++
		}
	}
	if here >= MaxWorkers {
		return nil, fmt.Errorf("the canvas already has %d workers", MaxWorkers)
	}
	id := len(b.workers)
	// Pointers start along the bottom. The golden ratio spreads any number of them evenly, over the edge as over the color wheel.
	_, at := math.Modf(float64(id)*math.Phi + .5)
	w := &Worker{b: b, info: WorkerInfo{ID: id, SessionID: sessionID, Name: name, Color: hue(at)}, pos: Point{round(float64(b.width) * at), float64(b.height) - 20}}
	b.workers = append(b.workers, w)
	b.joined = append(b.joined, w.info)
	return w, nil
}

// hue is the color at t (0 to 1) around the color wheel, readable on light and dark.
func hue(t float64) string {
	c := func(n float64) int {
		k := math.Mod(n+t*12, 12)
		return int(math.Round(255 * (.5 - .375*max(-1, min(k-3, 9-k, 1)))))
	}
	return fmt.Sprintf("#%02x%02x%02x", c(0), c(8), c(4))
}

var closedCh = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

func isHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (b *Board) check(strokes []Stroke) ([]Stroke, error) {
	width, height := b.Size()
	if len(strokes) == 0 || len(strokes) > maxStrokes {
		return nil, fmt.Errorf("draw 1 to %d strokes at a time, not %d", maxStrokes, len(strokes))
	}
	total := 0
	out := make([]Stroke, len(strokes))
	fw, fh := float64(width), float64(height)
	for i, s := range strokes {
		total += len(s.Points)
		switch {
		case !isHexColor(s.Color):
			return nil, fmt.Errorf("stroke %d: color %q is not #rrggbb", i+1, s.Color)
		case !(s.Width > 0 && s.Width <= maxWidth):
			return nil, fmt.Errorf("stroke %d: width must be above 0 and at most %d", i+1, maxWidth)
		case s.Layer < 0 || s.Layer > MaxLayer:
			return nil, fmt.Errorf("stroke %d: layer must be 0 to %d", i+1, MaxLayer)
		case len(s.Points) == 0:
			return nil, fmt.Errorf("stroke %d has no points", i+1)
		case total > maxPoints:
			return nil, fmt.Errorf("draw at most %d points at a time", maxPoints)
		}
		pts := make([]Point, len(s.Points))
		for j, p := range s.Points {
			if math.IsNaN(p[0]+p[1]) || math.IsInf(p[0]+p[1], 0) {
				return nil, fmt.Errorf("stroke %d: point %d is not a number", i+1, j+1)
			}
			pts[j] = Point{min(max(p[0], 0), fw), min(max(p[1], 0), fh)}
		}
		s.Points = pts
		out[i] = s
	}
	return out, nil
}

// ErrLeft means the worker's pointer is no longer on the board.
var ErrLeft = errors.New("you left the canvas")

// Queue lets the worker's pointer draw the strokes after what it has to draw already. The channel closes when they are done or dropped.
func (w *Worker) Queue(strokes ...Stroke) (<-chan struct{}, error) {
	strokes, err := w.b.check(strokes)
	if err != nil {
		return nil, err
	}
	return w.do(&job{strokes: strokes})
}

// Pending returns a channel that closes when everything the worker has to draw so far is done.
func (w *Worker) Pending() <-chan struct{} {
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	if n := len(w.jobs); n > 0 {
		return w.jobs[n-1].done
	}
	return closedCh
}

func (w *Worker) do(j *job) (<-chan struct{}, error) {
	j.done = make(chan struct{})
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	if w.info.Gone || w.leaving() {
		return nil, ErrLeft
	}
	w.jobs = append(w.jobs, j)
	return j.done, nil
}

func (w *Worker) leaving() bool { n := len(w.jobs); return n > 0 && w.jobs[n-1].leave }

// Stop lifts the pen where it is and drops what the worker still had to draw.
func (w *Worker) Stop() {
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	w.dropJobs()
}

func (w *Worker) dropJobs() {
	leaving := w.leaving()
	for _, j := range w.jobs {
		close(j.done)
	}
	w.jobs, w.pen, w.stroke, w.point = nil, nil, 0, 0
	if leaving {
		w.gone()
	}
}

func (w *Worker) gone() {
	w.info.Gone = true
	w.b.joined = append(w.b.joined, w.info)
}

// Leave takes the pointer off the board once it has drawn everything. What it drew stays.
func (w *Worker) Leave() { _, _ = w.do(&job{leave: true}) }

// Waiting reports how many pointers on the board have nothing to do, and how many there are.
func (b *Board) Waiting() (idle, here int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, w := range b.workers {
		if w.info.Gone {
			continue
		}
		here++
		if len(w.jobs) == 0 {
			idle++
		}
	}
	return idle, here
}

// Step moves every pointer by dt, sends the frame to the viewers and returns it.
func (b *Board) Step(dt time.Duration) Frame {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clock += dt
	f := Frame{T: b.clock.Milliseconds(), Workers: b.joined}
	b.joined = nil
	for _, w := range b.workers {
		if w.info.Gone {
			continue
		}
		pos, state := w.pos, w.state
		w.advance(dt.Seconds(), &f)
		if w.pos != pos || w.state != state {
			f.Cursors = append(f.Cursors, w.cursor())
		}
	}
	if !f.Empty() {
		b.send(f)
	}
	return f
}

func (b *Board) send(f Frame) {
	for ch := range b.viewers {
		select {
		case ch <- f:
		default:
			delete(b.viewers, ch)
			close(ch)
		}
	}
}

func (w *Worker) cursor() [4]float64 {
	return [4]float64{float64(w.info.ID), round(w.pos[0]), round(w.pos[1]), float64(w.state)}
}

func round(v float64) float64 { return math.Round(v*10) / 10 }

// advance spends left seconds on the worker's jobs. The caller holds the board's lock.
func (w *Worker) advance(left float64, f *Frame) {
	var ink []float64
	flush := func() {
		if len(ink) > 0 {
			f.Ink = append(f.Ink, Ink{Line: w.pen.ID, Points: ink})
			ink = nil
		}
	}
	add := func(p Point) {
		p = Point{round(p[0]), round(p[1])}
		w.pen.points = append(w.pen.points, p)
		ink = append(ink, p[0], p[1])
	}
	defer func() {
		if w.pen != nil {
			flush()
		}
	}()
	w.state = stateIdle
	for len(w.jobs) > 0 && left > 0 {
		j := w.jobs[0]
		if j.leave {
			close(j.done)
			w.jobs = nil
			w.info.Gone = true
			f.Workers = append(f.Workers, w.info)
			return
		}
		if w.stroke >= len(j.strokes) {
			close(j.done)
			w.jobs[0] = nil
			w.jobs = w.jobs[1:]
			if len(w.jobs) == 0 {
				w.jobs = nil
			}
			w.stroke, w.point = 0, 0
			continue
		}
		s := j.strokes[w.stroke]
		speed := drawSpeed
		w.state = stateDraw
		if w.point == 0 {
			speed, w.state = hoverSpeed, stateHover
		}
		to := s.Points[w.point]
		dx, dy := to[0]-w.pos[0], to[1]-w.pos[1]
		dist := math.Sqrt(dx*dx + dy*dy)
		if dist > speed*left {
			k := speed * left / dist
			w.pos = Point{w.pos[0] + dx*k, w.pos[1] + dy*k}
			if w.pen != nil {
				add(w.pos)
			}
			return
		}
		left -= dist / speed
		w.pos = to
		if w.point == 0 {
			w.pen = &line{Line: Line{ID: len(w.b.lines), Worker: w.info.ID, Color: s.Color, Width: s.Width, Layer: s.Layer}}
			w.b.lines = append(w.b.lines, w.pen)
			f.Lines = append(f.Lines, w.pen.Line)
		}
		add(to)
		if w.point++; w.point == len(s.Points) {
			flush()
			w.pen, w.point = nil, 0
			w.stroke++
		}
	}
}

// Watch returns the frames from now on, the first holding the whole picture. The channel closes when the viewer falls too far behind; stop ends the watch.
func (b *Board) Watch() (frames <-chan Frame, stop func()) {
	ch := make(chan Frame, viewerBacklog)
	b.mu.Lock()
	defer b.mu.Unlock()
	ch <- b.whole()
	b.viewers[ch] = true
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.viewers[ch] {
			delete(b.viewers, ch)
			close(ch)
		}
	}
}

// Whole is the frame that holds everything.
func (b *Board) Whole() Frame {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.whole()
}

func (b *Board) whole() Frame {
	f := Frame{T: b.clock.Milliseconds(), Width: b.width, Height: b.height}
	if len(b.workers) > 0 {
		f.Workers = make([]WorkerInfo, len(b.workers))
		for i, w := range b.workers {
			f.Workers[i] = w.info
			if !w.info.Gone {
				f.Cursors = append(f.Cursors, w.cursor())
			}
		}
	}
	if len(b.lines) > 0 {
		f.Lines = make([]Line, len(b.lines))
		f.Ink = make([]Ink, len(b.lines))
		for i, l := range b.lines {
			f.Lines[i] = l.Line
			pts := make([]float64, 2*len(l.points))
			for j, p := range l.points {
				pts[2*j], pts[2*j+1] = p[0], p[1]
			}
			f.Ink[i] = Ink{Line: l.ID, Points: pts}
		}
	}
	return f
}

// restore is a board with the picture of a saved Whole frame. Its painters are gone.
func restore(f Frame) *Board {
	b := NewBoard(f.Width, f.Height)
	b.clock = time.Duration(f.T) * time.Millisecond
	for _, info := range f.Workers {
		info.Gone = true
		b.workers = append(b.workers, &Worker{b: b, info: info})
	}
	byID := map[int]*line{}
	for _, l := range f.Lines {
		byID[l.ID] = &line{Line: l}
	}
	for _, ink := range f.Ink {
		if l := byID[ink.Line]; l != nil {
			for i := 0; i+1 < len(ink.Points); i += 2 {
				l.points = append(l.points, Point{ink.Points[i], ink.Points[i+1]})
			}
		}
	}
	for _, l := range f.Lines {
		if l := byID[l.ID]; len(l.points) > 0 {
			l.ID = len(b.lines)
			b.lines = append(b.lines, l)
		}
	}
	return b
}
