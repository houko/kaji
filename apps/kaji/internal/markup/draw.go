package markup

import (
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
)

// The marks keep one color on every theme, as they become part of the picture. The white rim keeps them visible on a picture of the same red.
var (
	ink = core.RGB(0xff3b30)
	rim = core.RGBA(0xffffff, .9)
)

const (
	// cos(0.5) and sin(0.5) for arrow head wings.
	arrowWingCos = 0.8775825618903728
	arrowWingSin = 0.479425538604203
)

// Draw draws the marks in the picture's pixels, with strokes of width unit.
func Draw(d *core.Drawing, marks []Mark, unit float32) {
	if len(marks) > 0 {
		// Pre-size d.Ops to avoid repeated backing-slice reallocations across large mark lists.
		estOps := 4 // Save + SetLineCap + SetLineJoin + Restore
		for _, m := range marks {
			if len(m.Points) == 0 {
				continue
			}
			switch m.Tool {
			case Box:
				if len(m.Points) >= 2 {
					estOps += 8
				}
			case Arrow:
				if len(m.Points) >= 2 {
					estOps += 12
				}
			case Pen:
				estOps += len(m.Points) + 8
			case Note:
				estOps += 15
				if len(m.Points) >= 2 {
					estOps += 8
				}
			}
		}
		d.Ops = slices.Grow(d.Ops, estOps)
	}
	d.Save()
	d.SetLineCap(core.CapRound).SetLineJoin(core.JoinRound)
	number := 0
	for _, m := range marks {
		if len(m.Points) == 0 {
			continue
		}
		switch m.Tool {
		case Box:
			outline(d, m, unit)
		case Arrow:
			arrow(d, m, unit)
		case Pen:
			pen(d, m)
			stroke(d, unit)
		case Note:
			number++
			outline(d, m, unit)
			badge(d, m.Points[0], number, unit)
		}
	}
	d.Restore()
}

func stroke(d *core.Drawing, unit float32) {
	d.SetStrokeColor(rim).SetLineWidth(unit * 2).Stroke()
	d.SetStrokeColor(ink).SetLineWidth(unit * 1.2).Stroke()
}

func outline(d *core.Drawing, m Mark, unit float32) {
	if len(m.Points) < 2 {
		return
	}
	a, b := m.Points[0], m.Points[1]
	minX, maxX := min(a.X, b.X), max(a.X, b.X)
	minY, maxY := min(a.Y, b.Y), max(a.Y, b.Y)
	d.BeginPath().RoundRect(float32(minX), float32(minY), float32(maxX-minX), float32(maxY-minY), unit)
	stroke(d, unit)
}

func arrow(d *core.Drawing, m Mark, unit float32) {
	if len(m.Points) < 2 {
		return
	}
	a, b := m.Points[0], m.Points[1]
	dx, dy := float64(b.X-a.X), float64(b.Y-a.Y)
	length := math.Sqrt(dx*dx + dy*dy)
	if length == 0 {
		return
	}
	x, y := float32(b.X), float32(b.Y)
	// A short arrow has a smaller head rather than one longer than itself.
	head := float64(min(6*unit, float32(length)*.6))
	// Rotate the unit direction vector (ux, uy) by ±0.5 rad without Atan2/Sincos.
	invLen := 1 / length
	ux, uy := dx*invLen, dy*invLen
	cx, sy := ux*arrowWingCos, uy*arrowWingSin
	sx, cy := ux*arrowWingSin, uy*arrowWingCos
	x1 := x - float32(head*(cx-sy))
	y1 := y - float32(head*(cy+sx))
	x2 := x - float32(head*(cx+sy))
	y2 := y - float32(head*(cy-sx))
	d.BeginPath().MoveTo(float32(a.X), float32(a.Y)).LineTo(x, y).MoveTo(x1, y1).LineTo(x, y).LineTo(x2, y2)
	stroke(d, unit)
}

// pen runs a smooth line through the middles between the points, which the points themselves bend.
func pen(d *core.Drawing, m Mark) {
	pts := m.Points
	first, last := pts[0], pts[len(pts)-1]
	d.BeginPath().MoveTo(float32(first.X), float32(first.Y))
	for i := 1; i < len(pts)-1; i++ {
		p, q := pts[i], pts[i+1]
		d.QuadTo(float32(p.X), float32(p.Y), float32(p.X+q.X)*0.5, float32(p.Y+q.Y)*0.5)
	}
	d.LineTo(float32(last.X), float32(last.Y))
}

func badge(d *core.Drawing, at core.Point, number int, unit float32) {
	x, y := float32(at.X), float32(at.Y)
	d.SetFillColor(rim).BeginPath().Ellipse(x, y, unit*5.6, unit*5.6).Fill()
	d.SetFillColor(ink).BeginPath().Ellipse(x, y, unit*5, unit*5).Fill()
	d.SetFillColor(core.RGB(0xffffff)).SetTextAlign(core.TextAlignCenter).SetTextBaseline(core.BaselineMiddle)
	d.FillText(strconv.Itoa(number), x, y, core.Font{Size: core.Points(unit * 6), Weight: core.FontWeightBold})
}
