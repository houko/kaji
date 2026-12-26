package markup

import (
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
)

// The marks keep one color on every theme, as they become part of the picture. The white rim keeps them visible on a picture of the same red.
var (
	ink = core.RGB(0xff3b30)
	rim = core.RGBA(0xffffff, .9)
)

// Draw draws the marks in the picture's pixels, with strokes of width unit.
func Draw(d *core.Drawing, marks []Mark, unit float32) {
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
	d.BeginPath().RoundRect(float32(min(a.X, b.X)), float32(min(a.Y, b.Y)), float32(max(a.X, b.X)-min(a.X, b.X)), float32(max(a.Y, b.Y)-min(a.Y, b.Y)), unit)
	stroke(d, unit)
}

func arrow(d *core.Drawing, m Mark, unit float32) {
	if len(m.Points) < 2 {
		return
	}
	a, b := m.Points[0], m.Points[1]
	length := distance(a, b)
	if length == 0 {
		return
	}
	x, y := float32(b.X), float32(b.Y)
	angle := math.Atan2(float64(b.Y-a.Y), float64(b.X-a.X))
	// A short arrow has a smaller head rather than one longer than itself.
	head := min(6*unit, length*.6)
	wing := func(turn float64) (float32, float32) {
		sin, cos := math.Sincos(angle + turn)
		return x - head*float32(cos), y - head*float32(sin)
	}
	x1, y1 := wing(.5)
	x2, y2 := wing(-.5)
	d.BeginPath().MoveTo(float32(a.X), float32(a.Y)).LineTo(x, y).MoveTo(x1, y1).LineTo(x, y).LineTo(x2, y2)
	stroke(d, unit)
}

// pen runs a smooth line through the middles between the points, which the points themselves bend.
func pen(d *core.Drawing, m Mark) {
	first, last := m.Points[0], m.Points[len(m.Points)-1]
	d.BeginPath().MoveTo(float32(first.X), float32(first.Y))
	for i := 1; i < len(m.Points)-1; i++ {
		p, q := m.Points[i], m.Points[i+1]
		d.QuadTo(float32(p.X), float32(p.Y), float32(p.X+q.X)/2, float32(p.Y+q.Y)/2)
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
