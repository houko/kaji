package phone

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// LoadTone is how much a reading asks for attention.
type LoadTone uint8

const (
	LoadCalm LoadTone = iota
	LoadHigh
	LoadCritical
)

// LoadColor is the color of a reading's track, line and warning. A calm one is as quiet as a note, so only a machine in trouble has a color.
func LoadColor(cx *core.Scope, tone LoadTone) core.Color {
	colors := ColorsOf(cx)
	switch tone {
	case LoadHigh:
		return colors.Waiting()
	case LoadCritical:
		return colors.Danger()
	}
	return colors.Faint()
}

const (
	meterTrack  core.Points = 6
	chartHeight core.Points = 96
	// noReading stands where a number will.
	noReading = "–"
)

// fraction keeps a share inside its track, 0 when there is no reading or it is not a number.
func fraction(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return min(max(v, 0), 1)
}

// Told is what fn says, nothing when it is nil.
func Told(fn func() string) string {
	if fn == nil {
		return ""
	}
	return fn()
}

func toneOf(fn func() LoadTone) LoadTone {
	if fn == nil {
		return LoadCalm
	}
	return fn()
}

// meterScale is how far a meter's texts follow the user's text size: at most to where three numbers still fit side by side on a narrow phone. Capped alike, they stay on one line with each other.
const meterScale = 1.25

// fitted caps a meter's text at meterScale and makes one that is still too long smaller before it is cut.
func fitted(t *core.Text) {
	t.MaxFontSizeMultiplier, t.AdjustsFontSizeToFit, t.MinimumFontScale = meterScale, true, .7
}

// loadLabel names a reading, with a warning after the name that tells a high one without its color: a triangle, and an octagon when it is critical.
func loadLabel(cx *core.Scope, name core.Text, tone func() LoadTone) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
		name,
		core.Show{When: func() bool { return tone() != LoadCalm }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(func() *core.SVG {
				if tone() == LoadCritical {
					return lucide.OctagonAlert()
				}
				return lucide.TriangleAlert()
			}, 13, func() core.Color { return LoadColor(cx, tone()) })}}
		}},
	}}
}

// loadName is the text of a loadLabel.
func loadName(cx *core.Scope, text func() string) core.Text {
	return Label(text, TypeMeta.Merge(core.Style{FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), ColorsOf(cx).Muted, 1)
}

// Meter is one live reading: its number over a slim track. Several share a row, each as wide as the others whatever their numbers say.
type Meter struct {
	TestID string
	Label  func() string
	Value  func() string
	// Share is how much of the track is filled, from 0 to 1. More than 1 fills it, and a negative share means that there is no reading yet.
	Share func() float64
	Tone  func() LoadTone
	// Note is a faint line under the track. Its line stays when it is empty, so meters beside each other line up.
	Note func() string
}

// Spoken is the meter in words. A LoadCard is read by its own label alone, so its caller adds these to it.
func (m Meter) Spoken() string {
	if m.Share() < 0 {
		return Spoken(m.Label(), noReading)
	}
	return Spoken(m.Label(), m.Value(), Told(m.Note))
}

func (m Meter) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	empty := func() bool { return m.Share() < 0 }
	// No reading is no warning either.
	tone := func() LoadTone {
		if empty() {
			return LoadCalm
		}
		return toneOf(m.Tone)
	}
	number := Label(func() string {
		if empty() {
			return noReading
		}
		return m.Value()
	}, core.Style{FontSize: 22, LineHeight: 28, FontWeight: ui.Semibold, FontVariant: core.FontTabularNums}, func() core.Color {
		if empty() {
			return colors.Faint()
		}
		return colors.Text()
	}, 1)
	name := loadName(cx, m.Label)
	fitted(&number)
	fitted(&name)
	kids := []core.Node{
		loadLabel(cx, name, tone),
		number,
		core.View{Style: core.Style{Height: core.Pt(meterTrack), CornerRadius: meterTrack / 2, Overflow: core.Hidden, Margin: core.Edges{Top: 4}}, StyleFunc: theme.Filled(colors.Surface3), Children: []core.Node{
			core.View{TestID: suffixed(m.TestID, "-fill"), Style: core.Style{Height: core.Pt(meterTrack), CornerRadius: meterTrack / 2}, StyleFunc: func() core.Style {
				s := core.Style{Width: core.Pct(float32(100 * fraction(m.Share()))), Background: LoadColor(cx, tone())}
				if m.Share() > 0 {
					// The least reading is still a dot.
					s.MinWidth = core.Pt(meterTrack)
				}
				return s
			}},
		}},
	}
	if m.Note != nil {
		note := Label(m.Note, core.Style{FontSize: 12, LineHeight: 16, MinHeight: core.Pt(16), FontVariant: core.FontTabularNums, Margin: core.Edges{Top: 5}}, colors.Faint, 1)
		fitted(&note)
		kids = append(kids, note)
	}
	return core.View{TestID: m.TestID, Role: core.RoleImage, LabelFunc: m.Spoken, Style: Grow, Children: kids}
}

// suffixed is the test id of a part, none for a component without one.
func suffixed(id, part string) string {
	if id == "" {
		return ""
	}
	return id + part
}

// LoadChart is a reading with its history, as wide as the page's column: the number now, and under it a line from zero to Top whose newest point is at the right edge.
type LoadChart struct {
	TestID string
	Label  func() string
	Value  func() string
	// Note stands faint at the right end of the number's line, or under the number when both do not fit.
	Note   func() string
	Values func() []float64
	// Top is the reading at the chart's upper edge. A higher one is drawn there.
	Top func() float64
	// Capacity is how many readings the full width holds, so a history that just began grows from the right.
	Capacity int
	Tone     func() LoadTone
}

func (c LoadChart) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	empty := func() bool { return len(c.Values()) == 0 }
	tone := func() LoadTone {
		if empty() {
			return LoadCalm
		}
		return toneOf(c.Tone)
	}
	value := func() string {
		if empty() {
			return noReading
		}
		return c.Value()
	}
	number := Label(value, core.Style{FontSize: 28, LineHeight: 34, FontWeight: ui.Semibold, FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink}, func() core.Color {
		if empty() {
			return colors.Faint()
		}
		return colors.Text()
	}, 1)
	head := []core.Node{number}
	if c.Note != nil {
		head = append(head, Label(c.Note, TypeMeta.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), TextAlign: core.TextAlignEnd}), colors.Faint, 0))
	}
	return core.View{TestID: c.TestID, Role: core.RoleImage, LabelFunc: func() string { return Spoken(c.Label(), value(), Told(c.Note)) }, Children: []core.Node{
		loadLabel(cx, loadName(cx, c.Label), tone),
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignBaseline, Gap: 10, RowGap: 0}, Children: head},
		core.Canvas{ElementsHidden: true, Style: core.Style{Width: core.Pct(100), Height: core.Pt(chartHeight), Margin: core.Edges{Top: 8}}, Draw: func(d *core.Drawing, size core.Size) {
			var ptsBuf [64]core.Point
			drawLoad(d, size, appendLoadPoints(ptsBuf[:0], c.Values(), c.Top(), c.Capacity, size), LoadColor(cx, tone()), colors.Surface3())
		}},
	}}
}

// chartDot is the radius of the newest reading's dot, which the chart keeps free at its sides and top.
const chartDot = 4

// loadPoints places the newest capacity values in a chart of size, the last at the right edge.
func loadPoints(values []float64, top float64, capacity int, size core.Size) []core.Point {
	return appendLoadPoints(nil, values, top, capacity, size)
}

func appendLoadPoints(dst []core.Point, values []float64, top float64, capacity int, size core.Size) []core.Point {
	capacity = max(capacity, 2)
	values = values[max(len(values)-capacity, 0):]
	w, h := float64(size.Width)-2*chartDot, float64(size.Height)-chartDot-1
	if w <= 0 || h <= 0 {
		return nil
	}
	n := len(values)
	if cap(dst) >= n {
		dst = dst[:n]
	} else {
		dst = make([]core.Point, n)
	}
	scaleX := w / float64(capacity-1)
	xBase := chartDot + scaleX*float64(capacity-n)
	invTop := 0.0
	if top > 0 {
		invTop = 1 / top
	}
	for i, v := range values {
		share := 0.0
		if invTop > 0 {
			share = fraction(v * invTop)
		}
		dst[i] = core.Point{
			X: core.Points(xBase + scaleX*float64(i)),
			Y: core.Points(chartDot + h*(1-share)),
		}
	}
	return dst
}

// drawLoad draws the points as a line over a soft fill, with a guide at half of the height and one at the base.
func drawLoad(d *core.Drawing, size core.Size, points []core.Point, line, guide core.Color) {
	w, base := float32(size.Width), float32(size.Height)-1
	d.SetFillColor(guide)
	d.BeginPath().Rect(0, chartDot+(base-chartDot)/2, w, 1).Fill()
	d.BeginPath().Rect(0, base, w, 1).Fill()
	if len(points) == 0 {
		return
	}
	path := func() {
		d.BeginPath().MoveTo(float32(points[0].X), float32(points[0].Y))
		for _, p := range points[1:] {
			d.LineTo(float32(p.X), float32(p.Y))
		}
	}
	last := points[len(points)-1]
	if len(points) > 1 {
		d.SetFillColor(line.Faded(.12))
		path()
		d.LineTo(float32(last.X), base).LineTo(float32(points[0].X), base).ClosePath().Fill()
		d.SetStrokeColor(line).SetLineWidth(2).SetLineJoin(core.JoinRound).SetLineCap(core.CapRound)
		path()
		d.Stroke()
	}
	d.SetFillColor(line).BeginPath().Ellipse(float32(last.X), float32(last.Y), chartDot, chartDot).Fill()
}
