package state

import (
	"slices"
	"strconv"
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

	lines map[int]*CanvasLine
	queue []protocol.CanvasFrame
	last  int64 // T of the last frame applied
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
		p.queue = nil
		p.start(f)
		return
	}
	p.queue = append(p.queue, f)
}

// Settled reports whether nothing moves until the next frame arrives.
func (p *CanvasPicture) Settled() bool { return len(p.queue) == 0 }

// Step moves the picture on to now. inked reports new lines or longer ones, and joined that painters came or left.
func (p *CanvasPicture) Step(now time.Time) (inked, joined bool) {
	at := now.UnixMilli() - p.lag - canvasDelay.Milliseconds()
	for len(p.queue) > 0 && p.queue[0].T <= at {
		f := p.queue[0]
		p.queue = p.queue[1:]
		inked = inked || len(f.Lines)+len(f.Ink) > 0
		joined = joined || len(f.Workers) > 0
		p.apply(f)
	}
	if len(p.queue) == 0 {
		return inked, joined
	}
	// On the way to the next frame. After a pause its pointers set off only one tick before it.
	next := p.queue[0]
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
	*p = CanvasPicture{Width: float32(f.Width), Height: float32(f.Height), lines: map[int]*CanvasLine{}, lag: p.lag, known: true}
	p.apply(f)
}

func (p *CanvasPicture) apply(f protocol.CanvasFrame) {
	p.last = f.T
	for _, w := range f.Workers {
		for w.ID >= len(p.Pointers) {
			p.Pointers = append(p.Pointers, &CanvasPointer{CanvasWorker: protocol.CanvasWorker{Gone: true}})
		}
		c := p.Pointers[w.ID]
		c.CanvasWorker, c.Tint = w, CanvasColor(w.Color)
	}
	for _, l := range f.Lines {
		if l.Layer < 0 || l.Layer >= len(p.Layers) {
			continue
		}
		line := &CanvasLine{Color: CanvasColor(l.Color), Width: float32(l.Width), Layer: l.Layer}
		p.lines[l.ID] = line
		p.Layers[l.Layer] = append(p.Layers[l.Layer], line)
		if w := p.pointer(float64(l.Worker)); w != nil {
			w.line = line
		}
	}
	for _, ink := range f.Ink {
		if line := p.lines[ink.Line]; line != nil {
			for xy := range slices.Chunk(ink.Points, 2) {
				if len(xy) == 2 {
					line.Points = append(line.Points, [2]float32{float32(xy[0]), float32(xy[1])})
				}
			}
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
	if !w.Drawing || w.line == nil || len(w.line.Points) == 0 {
		return nil, from, false
	}
	for _, above := range p.Layers[w.line.Layer+1:] {
		if len(above) > 0 {
			return nil, from, false
		}
	}
	return w.line, w.line.Points[len(w.line.Points)-1], true
}

// CanvasColor reads #rrggbb.
func CanvasColor(hex string) core.Color {
	v, err := strconv.ParseUint(hex[min(1, len(hex)):], 16, 32)
	if err != nil {
		return core.RGB(0x808080)
	}
	return core.RGB(uint32(v))
}
