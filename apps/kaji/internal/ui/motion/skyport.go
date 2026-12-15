package motion

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// The same enamel and compass engraving is used on handheld equipment, station panels and confirmation prompts. Artwork never takes a hit or focus.
func Gilt() core.Color { return core.RGB(0xffda90) }
func Deep() core.Color { return core.RGB(0x102039) }

func fillCanvas() core.Style {
	return core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), PointerEvents: core.PointerEventsNone}
}

func diamond(d *core.Drawing, x, y, r float32, c core.Color) {
	d.Save().Translate(x, y).Rotate(math.Pi/4).SetFillColor(c).FillRect(-r, -r, 2*r, 2*r).Restore()
}

// Sky paints the distant star field under transparent controls. Positions are deterministic so scrolling, edits and native repaints never cause flicker.
func Sky(tint func() core.Color) core.Node {
	return core.Canvas{Style: fillCanvas(), StyleFunc: func() core.Style {
		return core.Style{Gradients: []core.Gradient{core.LinearGradient(214, ui.Alpha(tint(), .12), core.Transparent, core.RGBA(0x5ca6b9, .08))}}
	}, Draw: func(d *core.Drawing, s core.Size) {
		w, h := float32(s.Width), float32(s.Height)
		if w < 1 || h < 1 {
			return
		}
		color := tint()
		for i := 1; i <= int(w*h/4400)+9; i++ {
			x, y := float32((i*631)%997)/997*w, float32((i*271+i*i)%983)/983*h
			if i%9 == 0 {
				diamond(d, x, y, 2.1, ui.Alpha(color, .44))
			}
			d.SetFillColor(ui.Alpha(color, .38)).FillRect(x, y, 1.4, 1.4)
		}
		d.Save().Translate(.78*w, .1*h)
		for _, r := range []float32{.36, .38, .59} {
			radius := min(w, h) * r
			d.SetLineWidth(1).SetStrokeColor(ui.Alpha(color, .13)).BeginPath().Arc(0, 0, radius, 0, 2*math.Pi, false).Stroke()
			for i := 0; i < 12; i++ {
				d.Rotate(math.Pi / 6)
				diamond(d, 0, radius, 2.2, ui.Alpha(color, .5))
			}
		}
		d.Restore()
	}}
}

// Crest is the icon socket shared by the compass, station inventory and radio.
func Crest(icon func() *core.SVG, size core.Points, selected func() bool) core.Node {
	lit := func() bool { return selected != nil && selected() }
	return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
		core.Canvas{Style: fillCanvas(), Draw: func(d *core.Drawing, s core.Size) {
			r := float32(min(s.Width, s.Height)) * .5
			if r < 4 {
				return
			}
			d.Save().Translate(r, r)
			trim, fill := core.RGB(0x7697af), core.RGB(0x1b3958)
			if lit() {
				trim, fill = Gilt(), core.RGB(0x24616b)
			}
			d.SetFillColor(fill).BeginPath().Arc(0, 0, r-2, 0, 2*math.Pi, false).Fill()
			d.SetStrokeColor(trim).SetLineWidth(1.2).BeginPath().Arc(0, 0, r-2, 0, 2*math.Pi, false).Stroke()
			for i := 0; i < 4; i++ {
				diamond(d, 0, r-2, min(2, r*.12), trim)
				d.Rotate(math.Pi / 2)
			}
			d.Restore()
		}},
		ui.Icon(icon, size*.47, func() core.Color {
			if lit() {
				return Gilt()
			}
			return core.RGB(0xd9eee9)
		}),
	}}
}

func Trim() core.Node {
	return core.Canvas{Style: fillCanvas(), Draw: func(d *core.Drawing, s core.Size) {
		w, h := float32(s.Width), float32(s.Height)
		if w < 70 || h < 32 {
			return
		}
		c := ui.Alpha(Gilt(), .75)
		for _, y := range []float32{1, h - 2} {
			d.SetFillColor(c).FillRect(16, y, 22, 1).FillRect(w-38, y, 22, 1)
			diamond(d, 41, y, 1.8, c)
			diamond(d, w-41, y, 1.8, c)
		}
	}}
}

// Use NSGo for focus trapping, dismissal, keyboard handling, safe areas and destructive actions. The game frame only owns paint and ornament.
type Dialog ui.Dialog
type Sheet ui.Sheet
type AlertDialog ui.AlertDialog
type CommandDialog ui.CommandDialog
type FormSection ui.FormSection

func frame(s core.Style) core.Style {
	return core.Style{CornerRadius: 18, Gradients: []core.Gradient{core.LinearGradient(145, core.RGBA(0x73cecb, .13), core.Transparent, core.RGBA(0xf5b950, .05))}, BorderWidth: 1, BorderColor: core.RGB(0xbea576), Overflow: core.Hidden}.Merge(s)
}
func (d Dialog) Render(cx *core.Scope) core.Node {
	d.Style = frame(d.Style)
	d.BackdropStyle = core.Style{Background: core.RGBA(0x040e20, .69)}.Merge(d.BackdropStyle)
	d.TitleStyle = core.Style{FontWeight: core.FontWeightSemibold, FontSize: 18}.Merge(d.TitleStyle)
	if d.TitleStyleFunc == nil {
		d.TitleStyleFunc = ui.Colored(ui.ColorsOf(cx).Accent)
	}
	if !d.Bare {
		d.Children = append([]core.Node{Trim()}, d.Children...)
	}
	return ui.Dialog(d)
}
func (d Sheet) Render(cx *core.Scope) core.Node {
	d.Style = frame(d.Style)
	d.Children = append([]core.Node{Trim()}, d.Children...)
	return ui.Sheet(d)
}
func (d AlertDialog) Render(cx *core.Scope) core.Node {
	node := ui.AlertDialog(d).Render(cx)
	if dialog, ok := node.(ui.Dialog); ok {
		return Dialog(dialog)
	}
	return node
}
func (d CommandDialog) Render(cx *core.Scope) core.Node {
	d.Style = frame(d.Style)
	return ui.CommandDialog(d)
}
func (s FormSection) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	own := s.CardStyleFunc
	s.CardStyleFunc = func() core.Style {
		st := core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border(), CornerRadius: 12}.Merge(s.CardStyle)
		if own != nil {
			st = st.Merge(own())
		}
		return st
	}
	section := ui.FormSection(s)
	// Render section headings as a divider with the same gold lozenge as dialogue choices. Preserve the heading's actual accessible title.
	if s.Title == "" && s.TitleFunc == nil {
		return ui.FormSection(s)
	}
	section.Title, section.TitleFunc = "", nil
	title := func() string {
		if s.TitleFunc != nil {
			return s.TitleFunc()
		}
		return s.Title
	}
	id := section.TestID
	section.TestID = ""
	section.Style = core.Style{}
	return core.View{TestID: id, Style: core.Style{Gap: 7}.Merge(s.Style), Children: []core.Node{
		core.Show{When: func() bool { return title() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
				ui.Text("✦", 16, ui.Semibold, colors.Accent),
				core.Text{Role: core.RoleHeader, ContentFunc: title, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 14, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
				core.View{Style: core.Style{Height: core.Pt(1), FlexGrow: 1}, StyleFunc: ui.Filled(colors.Border)},
			}}
		}}, section,
	}}
}

// Dial sets the current instrument inside the calibrated wheel shared by the Atelier and Clock tower.
func Dial(cx *core.Scope, model string) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		size := min(core.Points(328), cx.Env().Window().Width*.58, cx.Env().Window().Height*.35)
		return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x55ebcf, .42), core.RGBA(0x55ebcf, .22), core.Transparent, core.Transparent)}}, Children: []core.Node{
			core.Canvas{Style: core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}, Draw: func(d *core.Drawing, s core.Size) {
				r := float32(s.Width) * .5
				d.Save().Translate(r, r)
				for _, a := range []float32{.74, .88, .94} {
					d.SetStrokeColor(ui.Alpha(Gilt(), .62)).SetLineWidth(1).BeginPath().Arc(0, 0, r*a, 0, 2*math.Pi, false).Stroke()
				}
				for i := 0; i < 64; i++ {
					if i%16 == 0 {
						d.Save().Translate(0, -r*.91).Rotate(math.Pi/4).SetFillColor(Gilt()).FillRect(-6, -6, 12, 12).Restore()
					} else {
						d.SetFillColor(core.RGBA(0x7ee2cf, .86)).FillRect(-1, -r*.94, 2, 4)
					}
					d.Rotate(math.Pi / 32)
				}
				d.Restore()
			}},
			Miniature(model, size, size),
		}}
	})
}
