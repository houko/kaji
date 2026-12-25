//go:build !js

// Package canvas is a picture that many agents paint at once, each with a pointer of its own. The operating system has one pointer; a board has one per worker, moves them all on one clock and streams them to viewers. See docs/design/swarm-cursors.md.
package canvas

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sync"
	"time"
)

const (
	// Tick is how often pointers move and viewers get a frame. Viewers interpolate between frames.
	Tick = 50 * time.Millisecond

	drawSpeed  = 650.0  // pixels per second with the pen down
	hoverSpeed = 1300.0 // and with it up

	MaxWorkers = 64
	MaxLayer   = 9
	maxStrokes = 128
	maxPoints  = 4000
	maxWidth   = 200
	// viewerBacklog is how many frames a viewer may fall behind before it is dropped; it reconnects and gets the whole picture.
	viewerBacklog = 100
)

// Pointer states, as frames carry them.
const (
	stateIdle = iota
	stateHover
	stateDraw
)

type Point [2]float64

// Stroke is a line of one color drawn with a round pen. Layers are painted bottom up whatever the order of drawing, so a background painter that is slow never covers the work of a faster one.
type Stroke struct {
	Color  string  `json:"color"`
	Width  float64 `json:"width"`
	Layer  int     `json:"layer,omitempty"`
	Points []Point `json:"points"`
}

// WorkerInfo is a worker as viewers see it.
type WorkerInfo struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Gone  bool   `json:"gone,omitempty"`
}

// Line starts a stroke in a frame; its points follow in Points of this frame and later ones.
type Line struct {
	ID     int     `json:"id"`
	Worker int     `json:"worker"`
	Color  string  `json:"color"`
	Width  float64 `json:"width"`
	Layer  int     `json:"layer"`
}

// Ink adds points to a line, as x, y pairs.
type Ink struct {
	Line   int       `json:"line"`
	Points []float64 `json:"points"`
}

// Frame is what changed in one tick. The first frame of a viewer holds the whole picture.
type Frame struct {
	T       int64        `json:"t"` // milliseconds on the board's clock
	Width   int          `json:"width,omitempty"`
	Height  int          `json:"height,omitempty"`
	Workers []WorkerInfo `json:"workers,omitempty"`
	Lines   []Line       `json:"lines,omitempty"`
	Ink     []Ink        `json:"ink,omitempty"`
	// Cursors holds id, x, y and state of every pointer that moved or changed state.
	Cursors [][4]float64 `json:"cursors,omitempty"`
}

type line struct {
	Line
	points []Point
}

type job struct {
	strokes []Stroke
	pause   time.Duration
	done    chan struct{}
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
	Width, Height int

	mu      sync.Mutex
	clock   time.Duration
	workers []*Worker
	lines   []*line
	joined  []WorkerInfo // joined or left since the last frame
	viewers map[chan Frame]bool
}

func NewBoard(width, height int) *Board {
	return &Board{Width: width, Height: height, viewers: map[chan Frame]bool{}}
}

// Join puts a pointer on the board.
func (b *Board) Join(name, color string) (*Worker, error) {
	if !colorPattern.MatchString(color) {
		return nil, fmt.Errorf("color %q is not #rrggbb", color)
	}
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
	// Pointers wait in a row along the bottom.
	w := &Worker{b: b, info: WorkerInfo{ID: id, Name: name, Color: color}, pos: Point{float64(b.Width) * (float64(id%30) + .5) / 30, float64(b.Height) - 20}}
	b.workers = append(b.workers, w)
	b.joined = append(b.joined, w.info)
	return w, nil
}

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (b *Board) check(strokes []Stroke) ([]Stroke, error) {
	if len(strokes) == 0 || len(strokes) > maxStrokes {
		return nil, fmt.Errorf("draw 1 to %d strokes at a time, not %d", maxStrokes, len(strokes))
	}
	total := 0
	out := make([]Stroke, len(strokes))
	for i, s := range strokes {
		total += len(s.Points)
		switch {
		case !colorPattern.MatchString(s.Color):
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
		s.Points = slices.Clone(s.Points)
		for j, p := range s.Points {
			if math.IsNaN(p[0]+p[1]) || math.IsInf(p[0]+p[1], 0) {
				return nil, fmt.Errorf("stroke %d: point %d is not a number", i+1, j+1)
			}
			s.Points[j] = Point{min(max(p[0], 0), float64(b.Width)), min(max(p[1], 0), float64(b.Height))}
		}
		out[i] = s
	}
	return out, nil
}

// ErrLeft means the worker's pointer is no longer on the board.
var ErrLeft = errors.New("you left the canvas")

// Draw moves the worker's pointer along the strokes and returns when the last one is done. When ctx ends first the pen is lifted where it is.
func (w *Worker) Draw(ctx context.Context, strokes ...Stroke) error {
	strokes, err := w.b.check(strokes)
	if err != nil {
		return err
	}
	return w.do(ctx, &job{strokes: strokes})
}

// Pause keeps the pointer still for d of the board's time.
func (w *Worker) Pause(ctx context.Context, d time.Duration) error {
	return w.do(ctx, &job{pause: d})
}

func (w *Worker) do(ctx context.Context, j *job) error {
	j.done = make(chan struct{})
	w.b.mu.Lock()
	if w.info.Gone {
		w.b.mu.Unlock()
		return ErrLeft
	}
	w.jobs = append(w.jobs, j)
	w.b.mu.Unlock()
	select {
	case <-j.done:
		return nil
	case <-ctx.Done():
	}
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	if i := slices.Index(w.jobs, j); i >= 0 {
		w.jobs = slices.Delete(w.jobs, i, i+1)
		if i == 0 {
			w.stroke, w.point, w.pen = 0, 0, nil
		}
	}
	return ctx.Err()
}

// Leave takes the pointer off the board. What it drew stays.
func (w *Worker) Leave() {
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	if w.info.Gone {
		return
	}
	w.info.Gone = true
	for _, j := range w.jobs {
		close(j.done)
	}
	w.jobs, w.pen = nil, nil
	w.b.joined = append(w.b.joined, w.info)
}

// Waiting reports how many workers on the board have nothing to do, and how many there are.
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

// Run moves the pointers in real time until ctx ends.
func (b *Board) Run(ctx context.Context) {
	t := time.NewTicker(Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.Step(Tick)
		}
	}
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
	for ch := range b.viewers {
		select {
		case ch <- f:
		default:
			delete(b.viewers, ch)
			close(ch)
		}
	}
	return f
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
		if j.pause > 0 {
			spent := min(j.pause.Seconds(), left)
			left -= spent
			j.pause -= time.Duration(math.Ceil(spent * float64(time.Second)))
			w.state = stateIdle
		}
		if j.pause <= 0 && w.stroke >= len(j.strokes) {
			close(j.done)
			w.jobs = w.jobs[1:]
			w.stroke, w.point = 0, 0
			continue
		}
		if j.pause > 0 {
			return
		}
		s := j.strokes[w.stroke]
		speed := drawSpeed
		w.state = stateDraw
		if w.point == 0 {
			speed, w.state = hoverSpeed, stateHover
		}
		to := s.Points[w.point]
		dist := math.Hypot(to[0]-w.pos[0], to[1]-w.pos[1])
		if dist > speed*left {
			k := speed * left / dist
			w.pos = Point{w.pos[0] + (to[0]-w.pos[0])*k, w.pos[1] + (to[1]-w.pos[1])*k}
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
	f := Frame{T: b.clock.Milliseconds(), Width: b.Width, Height: b.Height}
	for _, w := range b.workers {
		f.Workers = append(f.Workers, w.info)
		if !w.info.Gone {
			f.Cursors = append(f.Cursors, w.cursor())
		}
	}
	for _, l := range b.lines {
		f.Lines = append(f.Lines, l.Line)
		pts := make([]float64, 0, 2*len(l.points))
		for _, p := range l.points {
			pts = append(pts, p[0], p[1])
		}
		f.Ink = append(f.Ink, Ink{Line: l.ID, Points: pts})
	}
	ch <- f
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
