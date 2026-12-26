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
	inline [24]Point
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
	active        int // non-gone workers
	lines         []*line
	lineSlab      []line
	joined        []WorkerInfo // joined or left since the last frame
	viewers       map[chan Frame]bool
	wake          chan struct{} // tells a clock that stands still that there is something to do
}

func (b *Board) newLine(meta Line) *line {
	if len(b.lineSlab) == 0 {
		b.lineSlab = make([]line, 32)
	}
	l := &b.lineSlab[0]
	b.lineSlab = b.lineSlab[1:]
	l.Line = meta
	l.points = l.inline[:0]
	return l
}

func NewBoard(width, height int) *Board {
	return &Board{width: width, height: height, viewers: map[chan Frame]bool{}, wake: make(chan struct{}, 1)}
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
	b.width, b.height, b.lines, b.lineSlab = width, height, nil, nil
	for _, w := range b.workers {
		w.dropJobs()
		w.pos = Point{min(w.pos[0], float64(width)), min(w.pos[1], float64(height))}
	}
	b.workers = slices.DeleteFunc(b.workers, func(w *Worker) bool { return w.info.Gone })
	b.active = len(b.workers)
	for i, w := range b.workers {
		w.info.ID = i
	}
	b.joined = nil
	b.send(b.whole())
}

// Join puts a pointer on the board, for the session sessionID. A session that had one gets it back, with its color.
func (b *Board) Join(sessionID, name string) (*Worker, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := slices.IndexFunc(b.workers, func(w *Worker) bool { return w.info.SessionID == sessionID }); i >= 0 {
		w := b.workers[i]
		if w.leaving() {
			n := len(w.jobs) - 1
			close(w.jobs[n].done)
			w.jobs = w.jobs[:n]
		}
		if !w.info.Gone {
			return w, nil
		}
		if b.active >= MaxWorkers {
			return nil, errFull
		}
		w.info.Gone, w.info.Name = false, name
		w.pos = b.startPlace(w.info.ID)
		b.arrive(w)
		return w, nil
	}
	if b.active >= MaxWorkers {
		return nil, errFull
	}
	id := len(b.workers)
	w := &Worker{b: b, info: WorkerInfo{ID: id, SessionID: sessionID, Name: name, Color: hue(spread(id))}, pos: b.startPlace(id)}
	b.workers = append(b.workers, w)
	b.arrive(w)
	return w, nil
}

var errFull = fmt.Errorf("the canvas already has %d workers", MaxWorkers)

// arrive tells the viewers of a pointer that is new or back. The caller holds the lock.
func (b *Board) arrive(w *Worker) {
	b.active++
	// The next step sees it come to rest, so viewers learn its place although it may never draw.
	w.state = stateHover
	b.joined = append(b.joined, w.info)
	b.poke()
}

// spread is a place from 0 to 1 for the pointer id. The golden ratio spreads any number of them evenly, over the edge as over the color wheel.
func spread(id int) float64 {
	_, at := math.Modf(float64(id)*math.Phi + .5)
	return at
}

// startPlace is where a pointer starts, along the bottom.
func (b *Board) startPlace(id int) Point {
	return Point{round(float64(b.width) * spread(id)), float64(b.height) - 20}
}

const hexDigits = "0123456789abcdef"

// hue is the color at t (0 to 1) around the color wheel, readable on light and dark.
func hue(t float64) string {
	c := func(n float64) byte {
		k := math.Mod(n+t*12, 12)
		return byte(int(math.Round(255 * (.5 - .375*max(-1, min(k-3, 9-k, 1))))))
	}
	r, g, b := c(0), c(8), c(4)
	var buf [7]byte
	buf[0] = '#'
	buf[1] = hexDigits[r>>4]
	buf[2] = hexDigits[r&0xf]
	buf[3] = hexDigits[g>>4]
	buf[4] = hexDigits[g&0xf]
	buf[5] = hexDigits[b>>4]
	buf[6] = hexDigits[b&0xf]
	return string(buf[:])
}

var closedCh = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

var hexDigitTable = func() [256]bool {
	var t [256]bool
	for c := '0'; c <= '9'; c++ {
		t[c] = true
	}
	for c := 'a'; c <= 'f'; c++ {
		t[c] = true
	}
	for c := 'A'; c <= 'F'; c++ {
		t[c] = true
	}
	return t
}()

func isHexColor(s string) bool {
	return len(s) == 7 && s[0] == '#' &&
		hexDigitTable[s[1]] && hexDigitTable[s[2]] &&
		hexDigitTable[s[3]] && hexDigitTable[s[4]] &&
		hexDigitTable[s[5]] && hexDigitTable[s[6]]
}

func (b *Board) check(strokes []Stroke) ([]Stroke, error) {
	width, height := b.Size()
	if len(strokes) == 0 || len(strokes) > maxStrokes {
		return nil, fmt.Errorf("draw 1 to %d strokes at a time, not %d", maxStrokes, len(strokes))
	}
	total := 0
	for i := range strokes {
		s := &strokes[i]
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
	}
	out := make([]Stroke, len(strokes))
	allPts := make([]Point, total)
	fw, fh := float64(width), float64(height)
	off := 0
	for i := range strokes {
		s := strokes[i]
		n := len(s.Points)
		end := off + n
		pts := allPts[off:end:end]
		src := s.Points
		if n > 0 {
			_ = pts[n-1]
			_ = src[n-1]
			for j := 0; j < n; j++ {
				p := src[j]
				sum := p[0] + p[1]
				if sum-sum != 0 {
					return nil, fmt.Errorf("stroke %d: point %d is not a number", i+1, j+1)
				}
				pts[j] = Point{min(max(p[0], 0), fw), min(max(p[1], 0), fh)}
			}
		}
		s.Points = pts
		out[i] = s
		off = end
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
	w.b.poke()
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
	if !w.info.Gone {
		w.info.Gone = true
		w.b.active--
	}
	w.b.joined = append(w.b.joined, w.info)
}

// Leave takes the pointer off the board once it has drawn everything. What it drew stays.
func (w *Worker) Leave() { _, _ = w.do(&job{leave: true}) }

// drop takes the pointers of a session off the board at once.
func (b *Board) drop(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, w := range b.workers {
		if w.info.SessionID != sessionID || w.info.Gone {
			continue
		}
		w.dropJobs()
		if !w.info.Gone {
			w.gone()
		}
		b.poke()
	}
}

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

// poke wakes the board's clock, or keeps it from stopping. The caller holds the lock.
func (b *Board) poke() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// busy reports whether the next step has something to show, and how many pointers are on the board. When it has nothing, only what happens from now on wakes the clock.
func (b *Board) busy() (busy bool, here int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	busy = len(b.joined) > 0 || slices.ContainsFunc(b.workers, func(w *Worker) bool {
		return !w.info.Gone && (len(w.jobs) > 0 || w.state != stateIdle)
	})
	if !busy {
		select {
		case <-b.wake:
		default:
		}
	}
	return busy, b.active
}

// Step moves every pointer by dt, sends the frame to the viewers and returns it.
func (b *Board) Step(dt time.Duration) Frame {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clock += dt
	f := Frame{T: b.clock.Milliseconds(), Workers: b.joined}
	b.joined = nil
	var inkSlab []float64
	active := b.active
	dtSec := dt.Seconds()
	for _, w := range b.workers {
		if w.info.Gone {
			continue
		}
		if len(w.jobs) == 0 {
			if w.state != stateIdle {
				w.state = stateIdle
				if f.Cursors == nil && active > 0 {
					f.Cursors = make([][4]float64, 0, active)
				}
				f.Cursors = append(f.Cursors, w.cursor())
			}
			continue
		}
		pos, state := w.pos, w.state
		w.advance(dtSec, &f, &inkSlab, active)
		if w.pos != pos || w.state != state {
			if f.Cursors == nil && active > 0 {
				f.Cursors = make([][4]float64, 0, active)
			}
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
func (w *Worker) advance(left float64, f *Frame, inkSlab *[]float64, activeHint int) {
	inkStart := len(*inkSlab)
	w.state = stateIdle
	for len(w.jobs) > 0 && left > 0 {
		j := w.jobs[0]
		if j.leave {
			if w.pen != nil && len(*inkSlab) > inkStart {
				if f.Ink == nil && activeHint > 0 {
					f.Ink = make([]Ink, 0, activeHint)
				}
				f.Ink = append(f.Ink, Ink{Line: w.pen.ID, Points: (*inkSlab)[inkStart:len(*inkSlab):len(*inkSlab)]})
			}
			close(j.done)
			w.jobs = nil
			w.info.Gone = true
			w.b.active--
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
				p := Point{round(w.pos[0]), round(w.pos[1])}
				w.pen.points = append(w.pen.points, p)
				if *inkSlab == nil && activeHint > 0 {
					*inkSlab = make([]float64, 0, activeHint*4)
				}
				*inkSlab = append(*inkSlab, p[0], p[1])
			}
			break
		}
		left -= dist / speed
		w.pos = to
		if w.point == 0 {
			w.pen = w.b.newLine(Line{ID: len(w.b.lines), Worker: w.info.ID, Color: s.Color, Width: s.Width, Layer: s.Layer})
			w.b.lines = append(w.b.lines, w.pen)
			f.Lines = append(f.Lines, w.pen.Line)
			inkStart = len(*inkSlab)
		}
		p := Point{round(to[0]), round(to[1])}
		w.pen.points = append(w.pen.points, p)
		if *inkSlab == nil && activeHint > 0 {
			*inkSlab = make([]float64, 0, activeHint*4)
		}
		*inkSlab = append(*inkSlab, p[0], p[1])
		if w.point++; w.point == len(s.Points) {
			if len(*inkSlab) > inkStart {
				if f.Ink == nil && activeHint > 0 {
					f.Ink = make([]Ink, 0, activeHint)
				}
				f.Ink = append(f.Ink, Ink{Line: w.pen.ID, Points: (*inkSlab)[inkStart:len(*inkSlab):len(*inkSlab)]})
				inkStart = len(*inkSlab)
			}
			w.pen, w.point = nil, 0
			w.stroke++
		}
	}
	if w.pen != nil && len(*inkSlab) > inkStart {
		if f.Ink == nil && activeHint > 0 {
			f.Ink = make([]Ink, 0, activeHint)
		}
		f.Ink = append(f.Ink, Ink{Line: w.pen.ID, Points: (*inkSlab)[inkStart:len(*inkSlab):len(*inkSlab)]})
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
		if b.active > 0 {
			f.Cursors = make([][4]float64, 0, b.active)
		}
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
		totalPts := 0
		for _, l := range b.lines {
			totalPts += len(l.points)
		}
		allPts := make([]float64, 2*totalPts)
		off := 0
		for i, l := range b.lines {
			f.Lines[i] = l.Line
			n := len(l.points)
			end := off + 2*n
			pts := allPts[off:end:end]
			if n > 0 {
				src := l.points
				_ = pts[2*n-1]
				_ = src[n-1]
				for j := 0; j < n; j++ {
					p := src[j]
					pts[2*j] = p[0]
					pts[2*j+1] = p[1]
				}
			}
			f.Ink[i] = Ink{Line: l.ID, Points: pts}
			off = end
		}
	}
	return f
}

// restore is a board with the picture of a saved Whole frame. Its painters are gone.
func restore(f Frame) *Board {
	b := NewBoard(f.Width, f.Height)
	b.clock = time.Duration(f.T) * time.Millisecond
	if len(f.Workers) > 0 {
		b.workers = make([]*Worker, len(f.Workers))
		wSlab := make([]Worker, len(f.Workers))
		for i, info := range f.Workers {
			info.Gone = true
			wSlab[i] = Worker{b: b, info: info}
			b.workers[i] = &wSlab[i]
		}
	}
	if len(f.Lines) == 0 {
		return b
	}
	b.lineSlab = make([]line, len(f.Lines))
	// Fast dense lookup when line IDs are 0..len(f.Lines)-1 (the standard Whole() output).
	dense := true
	for i, l := range f.Lines {
		if l.ID != i {
			dense = false
			break
		}
	}
	var denseLines []*line
	var byID map[int]*line
	if dense {
		denseLines = make([]*line, len(f.Lines))
		for i, l := range f.Lines {
			ln := b.newLine(l)
			denseLines[i] = ln
		}
	} else {
		byID = make(map[int]*line, len(f.Lines))
		for _, l := range f.Lines {
			byID[l.ID] = b.newLine(l)
		}
	}
	// Pre-allocate one shared backing slab for lines that exceed inline capacity.
	overflowPts := 0
	for _, ink := range f.Ink {
		if n := len(ink.Points) / 2; n > 24 {
			overflowPts += n
		}
	}
	var ptSlab []Point
	if overflowPts > 0 {
		ptSlab = make([]Point, 0, overflowPts)
	}
	for _, ink := range f.Ink {
		var l *line
		if dense {
			if ink.Line >= 0 && ink.Line < len(denseLines) {
				l = denseLines[ink.Line]
			}
		} else {
			l = byID[ink.Line]
		}
		if l == nil {
			continue
		}
		n := len(ink.Points) / 2
		if n == 0 {
			continue
		}
		if len(l.points) == 0 && n > len(l.inline) && len(ptSlab)+n <= cap(ptSlab) {
			off := len(ptSlab)
			ptSlab = ptSlab[:off+n]
			l.points = ptSlab[off : off : off+n]
		}
		for i := 0; i+1 < len(ink.Points); i += 2 {
			l.points = append(l.points, Point{ink.Points[i], ink.Points[i+1]})
		}
	}
	b.lines = make([]*line, 0, len(f.Lines))
	for i, l := range f.Lines {
		var ln *line
		if dense {
			ln = denseLines[i]
		} else {
			ln = byID[l.ID]
		}
		if len(ln.points) > 0 {
			ln.ID = len(b.lines)
			b.lines = append(b.lines, ln)
		}
	}
	return b
}
