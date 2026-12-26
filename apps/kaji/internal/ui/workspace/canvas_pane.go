package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// canvasButton opens the canvas of a swarm from the document strip.
func canvasButton(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{
		When: func() bool { return app.CanvasSession() != "" && app.ActivePane.Get() != state.PaneCanvas },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			label := func() string { return locales.PaneCanvas(cx) }
			return motion.Button{
				TestID: "btn-canvas", LabelFunc: label,
				OnPress:  func(core.PressEvent) { app.OpenPane(state.PaneCanvas) },
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink, Gap: 5, Padding: core.Symmetric(4, 8)},
				Children: []core.Node{theme.Icon(lucide.Palette, 14, colors.Accent), theme.Textf(label, 12, ui.Medium, colors.Text)},
			}
		},
	}
}

// canvasPane shows the canvas of a swarm with every worker's pointer, live, and who is at work.
func canvasPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	v := app.NewCanvasView(cx)
	names := core.NewSignal(cx, true)
	wide := core.NewSignal(cx, false)
	loop := &gameloop.Loop{Rate: 60, OnDemand: true, MatchDisplayToRate: true, Idle: v.Picture.Settled, Update: func(time.Duration) { v.Step(time.Now()) }}
	v.Wake = loop.MarkDirty
	loop.Run(cx)

	nameWidths := map[string]float32{}
	cover := core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0)}
	above := cover
	above.PointerEvents = core.PointerEventsNone
	picture := core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Margin: core.All(10)}, Children: []core.Node{
		core.Canvas{TestID: "canvas-picture", Style: cover, LabelFunc: func() string {
			return locales.PaneCanvas(cx) + ", " + locales.CanvasPainting(cx, len(v.Painters.Get()))
		}, Draw: func(d *core.Drawing, size core.Size) {
			v.Inked.Get()
			drawPicture(d, size, &v.Picture)
		}},
		core.Canvas{TestID: "canvas-pointers", ElementsHidden: true, Style: above, Draw: func(d *core.Drawing, size core.Size) {
			v.Moved.Get()
			drawPointers(d, size, &v.Picture, names.Get(), nameWidths)
		}},
	}}

	message := func() string {
		switch {
		case app.CanvasSession() == "":
			return locales.CanvasNone(cx)
		case v.Failed.Get():
			return locales.CanvasFailed(cx)
		}
		return ""
	}
	return core.View{
		TestID:   "pane-canvas",
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		OnLayout: func(b core.Bounds) { wide.Set(b.Size.Width >= 640) },
		Children: []core.Node{
			core.Show{When: func() bool { return message() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "canvas-message", Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)}, Children: []core.Node{theme.Textf(message, 13, ui.Regular, colors.Muted)}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Height: core.Pt(34), Padding: core.Edges{Left: 14, Right: 8}, FlexShrink: core.NoShrink}, Children: []core.Node{
						core.View{TestID: "canvas-painting", Children: []core.Node{theme.Textf(func() string { return locales.CanvasPainting(cx, len(v.Painters.Get())) }, 12.5, ui.Medium, colors.Text)}},
						core.Show{When: func() bool { return v.Left.Get() > 0 }, Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string { return locales.CanvasLeft(cx, v.Left.Get()) }, 12.5, ui.Regular, colors.Muted)
						}},
						core.View{Style: core.Style{FlexGrow: 1}},
						motion.IconButton{TestID: "canvas-names", Icon: lucide.Tag, Size: 26, Selected: names.Get, LabelFunc: func() string { return locales.CanvasNames(cx) },
							OnPress: func() { names.Update(func(on bool) bool { return !on }) }},
					}},
					core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
						picture,
						core.Show{When: func() bool { return wide.Get() && len(v.Painters.Get()) > 0 }, Then: func(cx *core.Scope) core.Node { return painterList(cx, app, v) }},
					}},
				}}
			}},
		},
	}
}

// painterList names the workers at work. A press opens a worker's chat, unless it is on another host.
func painterList(cx *core.Scope, app *state.AppState, v *state.CanvasView) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{TestID: "canvas-painters", Style: core.Style{Width: core.Pt(170), FlexShrink: core.NoShrink, Margin: core.Edges{Top: 6, Right: 6}}, Children: []core.Node{
		core.Each(v.Painters.Get, func(p protocol.CanvasWorker) int { return p.ID }, func(cx *core.Scope, item func() protocol.CanvasWorker, _ func() int) core.Node {
			return motion.Button{
				TestID:    "canvas-painter-" + item().SessionID,
				LabelFunc: func() string { return item().Name },
				Disabled:  func() bool { return app.Session(item().SessionID) == nil },
				OnPress:   func(core.PressEvent) { app.SelectSession(item().SessionID); app.OpenPane(state.PaneChat) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(4, 8)},
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 4.5, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Background: state.CanvasColor(item().Color)} }},
					core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
				},
			}
		}),
	}}
}

// canvasFit is where the picture lies in an area of size, and its scale.
func canvasFit(size core.Size, p *state.CanvasPicture) (x, y, scale float32) {
	w, h := float32(size.Width), float32(size.Height)
	if p.Width <= 0 || p.Height <= 0 || w <= 0 || h <= 0 {
		return 0, 0, 0
	}
	scale = min(w/p.Width, h/p.Height)
	return (w - p.Width*scale) / 2, (h - p.Height*scale) / 2, scale
}

func drawPicture(d *core.Drawing, size core.Size, p *state.CanvasPicture) {
	x, y, scale := canvasFit(size, p)
	if scale == 0 {
		return
	}
	d.Save().Translate(x, y).Scale(scale, scale)
	d.BeginPath().Rect(0, 0, p.Width, p.Height).Clip()
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, p.Width, p.Height)
	d.SetLineCap(core.CapRound).SetLineJoin(core.JoinRound)
	for _, layer := range p.Layers {
		for _, l := range layer {
			drawLine(d, l)
		}
	}
	d.Restore()
}

func drawLine(d *core.Drawing, l *state.CanvasLine) {
	if len(l.Points) == 0 {
		return
	}
	first := l.Points[0]
	if len(l.Points) == 1 {
		d.SetFillColor(l.Color).BeginPath().Ellipse(first[0], first[1], l.Width/2, l.Width/2).Fill()
		return
	}
	d.SetStrokeColor(l.Color).SetLineWidth(l.Width).BeginPath().MoveTo(first[0], first[1])
	for _, pt := range l.Points[1:] {
		d.LineTo(pt[0], pt[1])
	}
	d.Stroke()
}

// canvasArrow is a pointer with its tip at the origin.
var canvasArrow = [][2]float32{{0, 0}, {0, 16.5}, {4.2, 12.8}, {7, 19}, {10, 17.6}, {7.2, 11.6}, {12.4, 11.4}}

func drawPointers(d *core.Drawing, size core.Size, p *state.CanvasPicture, names bool, nameWidths map[string]float32) {
	x, y, scale := canvasFit(size, p)
	if scale == 0 {
		return
	}
	d.Save().Translate(x, y).Scale(scale, scale).SetLineCap(core.CapRound)
	for _, w := range p.Pointers {
		if w.Gone {
			continue
		}
		if l, from, ok := p.Tip(w); ok {
			d.SetStrokeColor(l.Color).SetLineWidth(l.Width).BeginPath().MoveTo(from[0], from[1]).LineTo(w.X, w.Y).Stroke()
		}
	}
	d.Restore()

	font := core.Font{Size: 11, Weight: core.FontWeightSemibold}
	white := core.RGB(0xffffff)
	d.SetStrokeColor(white).SetLineWidth(1.4).SetLineJoin(core.JoinRound)
	for _, w := range p.Pointers {
		if w.Gone {
			continue
		}
		px, py := x+w.X*scale, y+w.Y*scale
		if names {
			// Beside the arrow, and on its other side at the right edge.
			width, ok := nameWidths[w.Name]
			if !ok {
				width = d.TextMetrics(w.Name, font).Width
				if len(nameWidths) < 256 {
					nameWidths[w.Name] = width
				}
			}
			left := px + 13
			if left+width+12 > float32(size.Width) {
				left = px - width - 14
			}
			top := min(py+13, float32(size.Height)-17)
			d.SetFillColor(w.Tint).BeginPath().RoundRect(left, top, width+12, 17, 8.5).Fill()
			d.SetFillColor(white).FillText(w.Name, left+6, top+12.5, font)
		}
		d.BeginPath().MoveTo(px, py)
		for _, pt := range canvasArrow[1:] {
			d.LineTo(px+pt[0], py+pt[1])
		}
		d.ClosePath().SetFillColor(w.Tint).Fill().Stroke()
	}
}
