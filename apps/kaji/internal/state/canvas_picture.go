package state

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// canvasDelay is how far the view runs behind the daemon. Pointers glide from frame to frame, which needs the next frame, and frames come 50 ms apart when the network is steady.
const canvasDelay = 120 * time.Millisecond

// CanvasLine is a line of the picture, as far as it is drawn.
type CanvasLine struct {
	Color  core.Color
	Width  float32
	Layer  int
	Points [][2]float32

	inline [48][2]float32
}

// CanvasPointer is a painter's pointer, where the view shows it now.
type CanvasPointer struct {
	protocol.CanvasWorker
	Tint    core.Color
	X, Y    float32
	Drawing bool
	// at is its place in the last frame applied, and line what the painter draws or drew last.
	at   [2]float32
	line *CanvasLine
}

// CanvasPicture plays the frames of a canvas a moment after they were made.
type CanvasPicture struct {
	Width, Height float32
	// Layers holds the lines of each layer in the order they were started.
	Layers   [10][]*CanvasLine
	Pointers []*CanvasPointer // by worker ID; Gone ones have left

	lines      []*CanvasLine
	extraLines map[int]*CanvasLine
	queue      []protocol.CanvasFrame
	qHead      int
	topLayer   int   // highest layer index with at least one line, or -1
	last       int64 // T of the last frame applied
	// lag is the viewer's clock minus the canvas's, in milliseconds.
	lag   int64
	known bool
}

// Push takes in a frame that arrived at now.
func (p *CanvasPicture) Push(f protocol.CanvasFrame, now time.Time) {
	lag := now.UnixMilli() - f.T
	// A whole picture starts over, and a canvas that stood still while nobody painted runs late from then on. Otherwise the fastest frame tells the clocks apart best.
	if f.Width > 0 || !p.known || lag > p.lag+1000 {
		p.lag, p.known = lag, true
	}
	p.lag = min(p.lag, lag)
	if f.Width > 0 {
		p.start(f)
		return
	}
	p.queue = append(p.queue, f)
}

// Settled reports whether nothing moves until the next frame arrives.
func (p *CanvasPicture) Settled() bool { return p.qHead >= len(p.queue) }

// Step moves the picture on to now. inked reports new lines or longer ones, and joined that painters came or left.
func (p *CanvasPicture) Step(now time.Time) (inked, joined bool) {
	at := now.UnixMilli() - p.lag - canvasDelay.Milliseconds()
	for p.qHead < len(p.queue) && p.queue[p.qHead].T <= at {
		f := p.queue[p.qHead]
		p.queue[p.qHead] = protocol.CanvasFrame{}
		p.qHead++
		inked = inked || len(f.Lines)+len(f.Ink) > 0
		joined = joined || len(f.Workers) > 0
		p.apply(f)
	}
	if p.qHead >= len(p.queue) {
		p.queue = p.queue[:0]
		p.qHead = 0
		return inked, joined
	}
	if p.qHead > 32 && p.qHead*2 >= len(p.queue) {
		n := copy(p.queue, p.queue[p.qHead:])
		clear(p.queue[n:])
		p.queue = p.queue[:n]
		p.qHead = 0
	}
	// On the way to the next frame. After a pause its pointers set off only one tick before it.
	next := p.queue[p.qHead]
	from := max(p.last, next.T-50)
	k := float32(max(at-from, 0)) / float32(max(next.T-from, 1))
	for _, c := range next.Cursors {
		if w := p.pointer(c[0]); w != nil {
			w.X, w.Y = w.at[0]+(float32(c[1])-w.at[0])*k, w.at[1]+(float32(c[2])-w.at[1])*k
		}
	}
	return inked, joined
}

func (p *CanvasPicture) pointer(id float64) *CanvasPointer {
	if i := int(id); i >= 0 && i < len(p.Pointers) {
		return p.Pointers[i]
	}
	return nil
}

func (p *CanvasPicture) start(f protocol.CanvasFrame) {
	*p = CanvasPicture{
		Width:    float32(f.Width),
		Height:   float32(f.Height),
		topLayer: -1,
		lag:      p.lag,
		known:    true,
	}
	p.apply(f)
}

func (p *CanvasPicture) lineByID(id int) *CanvasLine {
	if uint(id) < uint(len(p.lines)) {
		return p.lines[id]
	}
	if p.extraLines != nil {
		return p.extraLines[id]
	}
	return nil
}

func (p *CanvasPicture) putLine(id int, line *CanvasLine) {
	if id >= 0 && id < 1<<20 && (id < len(p.lines)+4096 || id < 256) {
		if id >= len(p.lines) {
			need := id + 1
			if cap(p.lines) >= need {
				p.lines = p.lines[:need]
			} else {
				next := make([]*CanvasLine, need, max(need, len(p.lines)*2))
				copy(next, p.lines)
				p.lines = next
			}
		}
		p.lines[id] = line
		return
	}
	if p.extraLines == nil {
		p.extraLines = map[int]*CanvasLine{}
	}
	p.extraLines[id] = line
}

func (p *CanvasPicture) apply(f protocol.CanvasFrame) {
	p.last = f.T
	if len(f.Workers) > 0 {
		maxID := -1
		for _, w := range f.Workers {
			if w.ID > maxID {
				maxID = w.ID
			}
		}
		if maxID >= len(p.Pointers) {
			need := maxID + 1 - len(p.Pointers)
			slab := make([]CanvasPointer, need)
			oldLen := len(p.Pointers)
			p.Pointers = slices.Grow(p.Pointers, need)[:maxID+1]
			for i := range need {
				slab[i].Gone = true
				p.Pointers[oldLen+i] = &slab[i]
			}
		}
		for _, w := range f.Workers {
			c := p.Pointers[w.ID]
			c.CanvasWorker, c.Tint = w, CanvasColor(w.Color)
		}
	}
	if len(f.Lines) > 0 {
		var layerCounts [10]int
		validLines := 0
		maxLineID := -1
		for _, l := range f.Lines {
			if l.Layer < 0 || l.Layer >= len(p.Layers) {
				continue
			}
			layerCounts[l.Layer]++
			validLines++
			if l.ID > maxLineID && l.ID < 1<<20 {
				maxLineID = l.ID
			}
		}
		if maxLineID >= len(p.lines) && (maxLineID < len(p.lines)+4096 || maxLineID < 256) {
			need := maxLineID + 1
			if cap(p.lines) >= need {
				p.lines = p.lines[:need]
			} else {
				next := make([]*CanvasLine, need, max(need, len(p.lines)*2))
				copy(next, p.lines)
				p.lines = next
			}
		}
		for layer, cnt := range layerCounts {
			if cnt > 0 {
				p.Layers[layer] = slices.Grow(p.Layers[layer], cnt)
			}
		}
		lineSlab := make([]CanvasLine, validLines)
		idx := 0
		for _, l := range f.Lines {
			if l.Layer < 0 || l.Layer >= len(p.Layers) {
				continue
			}
			line := &lineSlab[idx]
			idx++
			line.Color = CanvasColor(l.Color)
			line.Width = float32(l.Width)
			line.Layer = l.Layer
			line.Points = line.inline[:0]
			p.putLine(l.ID, line)
			p.Layers[l.Layer] = append(p.Layers[l.Layer], line)
			if l.Layer > p.topLayer {
				p.topLayer = l.Layer
			}
			if w := p.pointer(float64(l.Worker)); w != nil {
				w.line = line
			}
		}
	}
	for _, ink := range f.Ink {
		if line := p.lineByID(ink.Line); line != nil {
			pts := ink.Points
			n := len(pts) / 2
			if n == 0 {
				continue
			}
			if cap(line.Points)-len(line.Points) < n {
				line.Points = slices.Grow(line.Points, n)
			}
			dst := line.Points
			for i := 0; i+1 < len(pts); i += 2 {
				dst = append(dst, [2]float32{float32(pts[i]), float32(pts[i+1])})
			}
			line.Points = dst
		}
	}
	for _, c := range f.Cursors {
		if w := p.pointer(c[0]); w != nil {
			w.X, w.Y = float32(c[1]), float32(c[2])
			w.at, w.Drawing = [2]float32{w.X, w.Y}, int(c[3]) == protocol.CanvasPointerDrawing
		}
	}
}

// Tip is the end of the line a pointer draws, which the picture does not have yet: from its last point to the pointer. Only a line that nothing can cover has one, since tips are drawn above the picture.
func (p *CanvasPicture) Tip(w *CanvasPointer) (line *CanvasLine, from [2]float32, ok bool) {
	if !w.Drawing || w.line == nil || len(w.line.Points) == 0 || w.line.Layer < p.topLayer {
		return nil, from, false
	}
	return w.line, w.line.Points[len(w.line.Points)-1], true
}

// CanvasColor reads #rrggbb.
func CanvasColor(hex string) core.Color {
	s := hex
	if len(s) > 0 && s[0] == '#' {
		s = s[1:]
	}
	if len(s) == 0 || len(s) > 8 {
		return core.RGB(0x808080)
	}
	var v uint32
	for i := range len(s) {
		c := s[i]
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			d = uint32(c - 'A' + 10)
		default:
			return core.RGB(0x808080)
		}
		v = v<<4 | d
	}
	return core.RGB(v)
}
