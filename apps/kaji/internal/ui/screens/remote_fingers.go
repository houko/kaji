package screens

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// remoteFingerSlop is how far two fingers slide side by side before they scroll, in points; remotePinchSlop how much their distance changes before they zoom, as a ratio.
	remoteFingerSlop = 8.0
	remotePinchSlop  = 0.1
)

// remoteFingers tells what two fingers on the frames do: they zoom the picture or scroll the host, whichever they start with, and nothing else until every finger is up.
type remoteFingers struct {
	// zoom scales the picture by scale since the second finger went down, keeping what was under from under to; scroll moves what is under from by d in all.
	zoom   func(scale float64, from, to core.Point)
	scroll func(from, d core.Point)

	at            map[int]core.Point
	first, second int
	from          core.Point
	spread        float64
	mode          remoteFingerMode
}

type remoteFingerMode int

const (
	remoteOneFinger  remoteFingerMode = iota
	remoteTwoStill                    // two fingers down that have not moved
	remoteTwoZoom                     // they zoom
	remoteTwoScroll                   // they scroll
	remoteTwoLifting                  // one of them is up again
)

// two reports whether a second finger took part in the touch in progress.
func (g *remoteFingers) two() bool { return g.mode != remoteOneFinger }

func (g *remoteFingers) handle(e core.TouchEvent) {
	if g.at == nil {
		g.at = map[int]core.Point{}
	}
	for _, t := range e.Touches {
		if t.Changed && (e.Phase == core.TouchEnd || e.Phase == core.TouchCancel) {
			delete(g.at, t.ID)
			if g.two() && (t.ID == g.first || t.ID == g.second) {
				g.mode = remoteTwoLifting
			}
			continue
		}
		if _, down := g.at[t.ID]; !down {
			if e.Phase != core.TouchStart || !t.Changed {
				continue
			}
			switch {
			case len(g.at) == 0:
				g.first = t.ID
			case len(g.at) == 1 && !g.two():
				g.second, g.mode = t.ID, remoteTwoStill
			}
		}
		g.at[t.ID] = t.Position
	}
	if len(g.at) == 0 {
		g.mode = remoteOneFinger
		return
	}
	switch {
	case e.Phase == core.TouchStart && g.mode == remoteTwoStill:
		g.from, g.spread = g.middle()
	case e.Phase == core.TouchMove && g.two() && g.mode != remoteTwoLifting:
		g.move()
	}
}

func (g *remoteFingers) move() {
	to, spread := g.middle()
	d := core.Point{X: to.X - g.from.X, Y: to.Y - g.from.Y}
	if g.mode == remoteTwoStill {
		switch {
		case g.spread > 0 && math.Abs(spread/g.spread-1) > remotePinchSlop:
			g.mode = remoteTwoZoom
		case math.Hypot(float64(d.X), float64(d.Y)) > remoteFingerSlop:
			g.mode = remoteTwoScroll
		}
	}
	switch g.mode {
	case remoteTwoZoom:
		g.zoom(spread/g.spread, g.from, to)
	case remoteTwoScroll:
		g.scroll(g.from, d)
	}
}

// middle is the point between the two fingers and how far they are apart.
func (g *remoteFingers) middle() (core.Point, float64) {
	a, b := g.at[g.first], g.at[g.second]
	return core.Point{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}, math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}
