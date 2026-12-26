package screens

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// remotePadSlop is how far a finger moves before it moves the pointer rather than taps, in points: small moves must reach it.
	remotePadSlop = 4.0
	// remotePadHold is how long a still finger waits before it takes hold of what is under the pointer.
	remotePadHold = 500 * time.Millisecond
	// remotePadDouble is how soon a tap follows another to make a double click.
	remotePadDouble = 300 * time.Millisecond
	// remotePadLead is how long after its last move the pointer stays where the finger brought it, whatever the frames say, which were taken before.
	remotePadLead = time.Second
	// remotePadMargin is the part of the view, from each edge, that a zoomed picture keeps free of the pointer.
	remotePadMargin = 0.2
)

// remotePad reads one finger on the frames as on a trackpad: it moves the pointer from where it is, clicks there with a tap, and drags once it has held still. remoteFingers reads two.
type remotePad struct {
	slide func(dx, dy float64)
	click func(clicks int)
	// hold presses the left button where the pointer is, or lets it go.
	hold  func(down bool)
	after func(time.Duration, func()) (stop func() bool)

	mode        remotePadMode
	id          int
	last        core.Point
	at, lastTap time.Duration
	taps        int
	stopHold    func() bool
}

// remotePadPointer is where the pointer is on the host's screen, from 0 to 1.
type remotePadPointer struct {
	active bool
	x, y   float64
}

// keepFromEdge is how far a picture moves so that at, on it, is remotePadMargin away from the edges of a view of length.
func keepFromEdge(at, length core.Points) core.Points {
	m := length * remotePadMargin
	return max(m-at, 0) - max(at-(length-m), 0)
}

type remotePadMode int

const (
	padUp remotePadMode = iota
	padStill
	padSlide
	padCarry
	padOver // another finger came
)

// handle follows e; two says that a second finger takes part.
func (p *remotePad) handle(e core.TouchEvent, two bool) {
	if two {
		p.leave(padOver)
	}
	for _, t := range e.Touches {
		if !t.Changed {
			continue
		}
		switch {
		case e.Phase == core.TouchStart && p.mode == padUp:
			p.mode, p.id, p.last, p.at = padStill, t.ID, t.Position, e.Time
			p.stopHold = p.after(remotePadHold, func() {
				if p.mode == padStill {
					p.mode = padCarry
					p.hold(true)
				}
			})
		case t.ID != p.id:
		case e.Phase == core.TouchMove:
			p.move(t.Position, e.Time)
		case e.Phase == core.TouchEnd && p.mode == padStill:
			if e.Time-p.lastTap > remotePadDouble {
				p.taps = 0
			}
			p.taps++
			p.lastTap = e.Time
			p.click(p.taps)
			p.leave(padOver)
		case e.Phase == core.TouchEnd || e.Phase == core.TouchCancel:
			p.leave(padOver)
		}
	}
	if (e.Phase == core.TouchEnd || e.Phase == core.TouchCancel) && !fingersLeft(e) {
		p.leave(padUp)
	}
}

func fingersLeft(e core.TouchEvent) bool {
	for _, t := range e.Touches {
		if !t.Changed {
			return true
		}
	}
	return false
}

func (p *remotePad) move(to core.Point, at time.Duration) {
	dx, dy := float64(to.X-p.last.X), float64(to.Y-p.last.Y)
	way := math.Hypot(dx, dy)
	switch p.mode {
	case padStill:
		if way <= remotePadSlop {
			return
		}
		p.leave(padSlide)
	case padSlide, padCarry:
	default:
		return
	}
	// Slower than the finger for a small button, faster to cross the screen in one go.
	k := 1.0
	if ms := float64(at-p.at) / float64(time.Millisecond); ms > 0 {
		k = min(0.5+1.2*way/ms, 2.5)
	}
	p.last, p.at = to, at
	p.slide(dx*k, dy*k)
}

func (p *remotePad) leave(next remotePadMode) {
	if p.stopHold != nil {
		p.stopHold()
		p.stopHold = nil
	}
	if p.mode == padCarry {
		p.hold(false)
	}
	p.mode = next
}
