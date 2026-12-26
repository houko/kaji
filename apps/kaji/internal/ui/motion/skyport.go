package motion

import (
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// The same enamel and compass engraving is used on handheld equipment, station panels and confirmation prompts. Artwork never takes a hit or focus.
func Gilt() core.Color { return core.RGB(0xffda90) }
func Deep() core.Color { return core.RGB(0x102039) }

// Flat supplies a shared compact/flat layout memo from the root shell so mounted ornaments and dialogs do not each subscribe independently to window resize events.
var Flat = core.NewKey[func() bool]("kaji.motion.flat", nil)

// flat reports a phone, tablet or window as narrow as a phone. The compact layout is a plain console: it draws none of the world's engraving, star field or rendered models.
func flat(cx *core.Scope) bool {
	if fn := Flat.Use(cx); fn != nil {
		return fn()
	}
	env := cx.Env()
	w := env.Window().Width
	return env.Idiom() == core.IdiomPhone || env.Idiom() == core.IdiomTablet || w > 0 && w < theme.CompactBreakpoint
}

// plain is flat as a control is built: the shell builds its pages again when the layout changes, so a control need not follow it.
func plain(cx *core.Scope) bool { return core.Untracked(cx, func() bool { return flat(cx) }) }

// ornament draws art on a wide window and plain, which may be nil for nothing, in the compact layout.
type ornament struct {
	art   core.Node
	plain func(cx *core.Scope) core.Node
}

func (o ornament) Render(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return flat(cx) }, Then: o.plain, Else: func(*core.Scope) core.Node { return o.art }}
}

func fillCanvas() core.Style {
	return core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), PointerEvents: core.PointerEventsNone}
}

const sqrt2 = float32(math.Sqrt2)

var ringSinCos = func() (pts [12][2]float32) {
	for i := range pts {
		a := float64(i+1) * (math.Pi / 6)
		s, c := math.Sincos(a)
		pts[i] = [2]float32{float32(s), float32(c)}
	}
	return pts
}()

var dialSinCos = func() (pts [64][2]float32) {
	for i := range pts {
		a := float64(i) * (math.Pi / 32)
		s, c := math.Sincos(a)
		pts[i] = [2]float32{float32(s), float32(c)}
	}
	return pts
}()

func addDiamondPath(d *core.Drawing, x, y, r float32) {
	h := r * sqrt2
	d.MoveTo(x, y-h).LineTo(x+h, y).LineTo(x, y+h).LineTo(x-h, y).ClosePath()
}

func diamond(d *core.Drawing, x, y, r float32, c core.Color) {
	d.SetFillColor(c).BeginPath()
	addDiamondPath(d, x, y, r)
	d.Fill()
}

// Sky paints the distant star field under transparent controls. Positions are deterministic so scrolling, edits and native repaints never cause flicker.
func Sky(tint func() core.Color) core.Node { return sky(tint, false) }

// QuietSky is Sky behind text one reads: its glow and small stars, without the diamonds and rings that cross the lines.
func QuietSky(tint func() core.Color) core.Node { return sky(tint, true) }

func sky(tint func() core.Color, quiet bool) core.Node {
	return ornament{art: core.Canvas{Style: fillCanvas(), StyleFunc: func() core.Style {
		return core.Style{Gradients: []core.Gradient{core.LinearGradient(214, ui.Alpha(tint(), .12), core.Transparent, core.RGBA(0x5ca6b9, .08))}}
	}, Draw: func(d *core.Drawing, s core.Size) {
		w, h := float32(s.Width), float32(s.Height)
		if w < 1 || h < 1 {
			return
		}
		color := tint()
		starColor := ui.Alpha(color, .38)
		diamondColor := ui.Alpha(color, .44)
		ringStroke := ui.Alpha(color, .13)
		ringDiamond := ui.Alpha(color, .5)
		n := int(w*h/4400) + 9
		d.Ops = slices.Grow(d.Ops, n+(n/9)*5+210)
		wx, hy := w/997, h/983
		// Batch all star-field diamonds into one path, then all stars into one path, avoiding per-star FillRect Path allocations.
		if n >= 9 && !quiet {
			d.SetFillColor(diamondColor).BeginPath()
			for i := 9; i <= n; i += 9 {
				x, y := float32((i*631)%997)*wx, float32((i*271+i*i)%983)*hy
				addDiamondPath(d, x, y, 2.1)
			}
			d.Fill()
		}
		d.SetFillColor(starColor).BeginPath()
		for i := 1; i <= n; i++ {
			x, y := float32((i*631)%997)*wx, float32((i*271+i*i)%983)*hy
			d.Rect(x, y, 1.4, 1.4)
		}
		d.Fill()
		if quiet {
			return
		}

		cx, cy := .78*w, .1*h
		minDim := min(w, h)
		d.SetLineWidth(1).SetStrokeColor(ringStroke)
		radii := [3]float32{minDim * .36, minDim * .38, minDim * .59}
		for _, radius := range radii {
			d.BeginPath().Arc(cx, cy, radius, 0, 2*math.Pi, false).Stroke()
		}
		const rd = float32(2.2) * sqrt2
		d.SetFillColor(ringDiamond).BeginPath()
		for _, radius := range radii {
			for _, sc := range ringSinCos {
				px, py := cx-radius*sc[0], cy+radius*sc[1]
				dx1, dy1 := rd*sc[0], -rd*sc[1]
				dx2, dy2 := rd*sc[1], rd*sc[0]
				d.MoveTo(px+dx1, py+dy1).LineTo(px+dx2, py+dy2).LineTo(px-dx1, py-dy1).LineTo(px-dx2, py-dy2).ClosePath()
			}
		}
		d.Fill()
	}}}
}

// Crest is the icon socket shared by the compass, station inventory and radio.
func Crest(icon func() *core.SVG, size core.Points, selected func() bool) core.Node {
	lit := func() bool { return selected != nil && selected() }
	socket := core.Style{Width: core.Pt(size), Height: core.Pt(size), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}
	return ornament{plain: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{Style: socket, Children: []core.Node{theme.Icon(icon, min(24, max(16, size*.6)), func() core.Color {
			if lit() {
				return colors.Accent()
			}
			return colors.Muted()
		})}}
	}, art: core.View{Style: socket, Children: []core.Node{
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
			dm := min(2, r*.12)
			rad := r - 2
			d.SetFillColor(trim).BeginPath()
			addDiamondPath(d, 0, rad, dm)
			addDiamondPath(d, -rad, 0, dm)
			addDiamondPath(d, 0, -rad, dm)
			addDiamondPath(d, rad, 0, dm)
			d.Fill()
			d.Restore()
		}},
		theme.Icon(icon, size*.47, func() core.Color {
			if lit() {
				return Gilt()
			}
			return core.RGB(0xd9eee9)
		}),
	}}}
}

func Trim() core.Node {
	return ornament{art: core.Canvas{Style: fillCanvas(), Draw: func(d *core.Drawing, s core.Size) {
		w, h := float32(s.Width), float32(s.Height)
		if w < 70 || h < 32 {
			return
		}
		c := ui.Alpha(Gilt(), .75)
		d.SetFillColor(c).BeginPath()
		for _, y := range [2]float32{1, h - 2} {
			d.Rect(16, y, 22, 1).Rect(w-38, y, 22, 1)
			addDiamondPath(d, 41, y, 1.8)
			addDiamondPath(d, w-41, y, 1.8)
		}
		d.Fill()
	}}}
}

// NSGo owns focus, safe areas, dismissal and confirmation. The game presents each request as an order from its district.
type Dialog ui.Dialog
type Sheet ui.Sheet
type AlertDialog ui.AlertDialog
type CommandDialog ui.CommandDialog
type FormSection ui.FormSection

func frame(s core.Style) core.Style {
	return core.Style{CornerRadius: 18, Gradients: []core.Gradient{core.LinearGradient(145, core.RGBA(0x73cecb, .13), core.Transparent, core.RGBA(0xf5b950, .05))}, BorderWidth: 1, BorderColor: core.RGB(0xbea576), Overflow: core.Hidden}.Merge(s)
}

// Dialogs keep a localized accessible title even when their visual title moves onto the banner.
func (d Dialog) Render(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return flat(cx) }, Then: func(cx *core.Scope) core.Node {
		// A page pushed from a control in a dialog would open under it.
		Look.Provide(cx, nil)
		return ui.Dialog(d)
	}, Else: d.framed}
}

func (d Dialog) framed(cx *core.Scope) core.Node {
	d.Style = frame(d.Style)
	d.BackdropStyle = core.Style{Background: core.RGBA(0x030c20, .76)}.Merge(d.BackdropStyle)
	if d.Bare {
		return ui.Dialog(d)
	}
	colors := ui.ColorsOf(cx)
	head := []core.Node{Trim()}
	if (d.Title != "" || d.TitleFunc != nil) && d.Leading == nil && d.Trailing == nil {
		if d.Description != "" || d.DescriptionFunc != nil {
			d.Leading = []core.Node{ornament{art: Portrait(guideFor(d.TestID), 36)}}
			d.TitleStyle = core.Style{FontWeight: core.FontWeightSemibold, FontSize: 17}.Merge(d.TitleStyle)
			d.Children = append(head, d.Children...)
			return ui.Dialog(d)
		}
		if d.Label == "" && d.LabelFunc == nil {
			d.Label, d.LabelFunc = d.Title, d.TitleFunc
		}
		title := core.Text{Content: d.Title, ContentFunc: d.TitleFunc, Role: core.RoleHeader, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontWeight: core.FontWeightSemibold, FontSize: 18}.Merge(d.TitleStyle), StyleFunc: d.TitleStyleFunc}
		if title.StyleFunc == nil {
			title.StyleFunc = theme.Colored(colors.Text)
		}
		d.Title, d.TitleFunc = "", nil
		heading := []core.Node{title}
		head = append(head, core.View{Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter, Padding: core.Symmetric(5, 2), FlexShrink: core.NoShrink}, Children: []core.Node{
			ornament{art: Portrait(guideFor(d.TestID), 42)},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 3}, Children: heading},
		}})
	}
	d.Children = append(head, d.Children...)
	return ui.Dialog(d)
}

func guideFor(id string) string {
	switch {
	case strings.Contains(id, "host"), strings.Contains(id, "pair"), strings.Contains(id, "bot"), strings.Contains(id, "provider"), strings.Contains(id, "ssh"):
		return "luna"
	case strings.Contains(id, "workspace"), strings.Contains(id, "git"), strings.Contains(id, "branch"), strings.Contains(id, "project"), strings.Contains(id, "commit"):
		return "ken"
	default:
		return "mira"
	}
}
func (d Sheet) Render(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return flat(cx) }, Then: func(cx *core.Scope) core.Node {
		Look.Provide(cx, nil)
		return ui.Sheet(d)
	}, Else: func(*core.Scope) core.Node {
		framed := d
		framed.Style = frame(d.Style)
		framed.Children = append([]core.Node{Trim()}, d.Children...)
		return ui.Sheet(framed)
	}}
}
func (d AlertDialog) Render(cx *core.Scope) core.Node {
	node := ui.AlertDialog(d).Render(cx)
	if dialog, ok := node.(ui.Dialog); ok {
		return Dialog(dialog)
	}
	return node
}
func (d CommandDialog) Render(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return flat(cx) }, Then: func(*core.Scope) core.Node { return ui.CommandDialog(d) }, Else: func(*core.Scope) core.Node {
		framed := d
		framed.Style = frame(d.Style)
		return ui.CommandDialog(framed)
	}}
}

// RevealChapter carries a pending deep link from the settings scroll host.
var RevealChapter = core.NewKey[func() string]("kaji.revealChapter", nil)

// The body stays mounted when folded, so drafts, selections and subscriptions survive a page turn.
func (s FormSection) Render(cx *core.Scope) core.Node {
	if look := Look.Use(cx); look != nil && look.Section != nil {
		return look.Section(cx, s)
	}
	if plain(cx) {
		return plainSection(cx, s)
	}
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, true)
	title := func() string {
		if s.TitleFunc != nil {
			return s.TitleFunc()
		}
		return s.Title
	}
	if target := RevealChapter.Use(cx); target != nil {
		cx.Effect(func() {
			if target() != "" {
				open.Set(true)
			}
		})
	}
	id := ""
	if s.TestID != "" {
		id = s.TestID + "-fold"
	}
	children := []core.Node{}
	if s.Title != "" || s.TitleFunc != nil {
		children = append(children, core.Show{When: func() bool { return title() != "" }, Then: func(cx *core.Scope) core.Node {
			return Button{TestID: id, LabelFunc: title, Expanded: open.Get, OnPress: func(core.PressEvent) { open.Update(func(was bool) bool { return !was }) },
				Style: core.Style{Direction: core.Row, Gap: 10, AlignItems: core.AlignCenter, MinHeight: core.Pt(38), Padding: core.Symmetric(3, 8), CornerRadius: 18, Hover: &core.Style{Background: core.RGBA(0x52decc, .14)}},
				Children: []core.Node{
					Crest(lucide.BookOpen, 30, open.Get),
					core.Text{Role: core.RoleHeader, ContentFunc: title, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Accent)},
					core.View{Style: core.Style{FlexGrow: 1, Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(colors.Accent(), .48)} }},
					theme.IconOf(func() *core.SVG {
						if open.Get() {
							return lucide.ChevronDown()
						}
						return lucide.ChevronRight()
					}, 16, colors.Accent),
				}}
		}})
	}
	body := []core.Node{core.View{Style: core.Style{Gap: 5, MinWidth: core.Pt(0)}.Merge(s.CardStyle), StyleFunc: s.CardStyleFunc, Children: s.Children}}
	if s.Footer != "" || s.FooterFunc != nil {
		body = append(body, core.Text{Content: s.Footer, ContentFunc: s.FooterFunc, Style: core.Style{FontSize: 12, LineHeight: 16, Padding: core.Symmetric(0, 12)}, StyleFunc: theme.Colored(colors.Muted)})
	}
	children = append(children, core.View{Style: core.Style{Gap: 6, MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
		if !open.Get() && title() != "" {
			return core.Style{Display: core.DisplayNone}
		}
		return core.Style{}
	}, Children: body})
	return core.View{TestID: s.TestID, Style: core.Style{Gap: 6, MinWidth: core.Pt(0)}.Merge(s.Style), Children: children}
}

// Dial sets the current instrument inside the calibrated wheel shared by the Atelier and Clock tower.
func Dial(cx *core.Scope, model string) core.Node {
	return core.Show{
		When: func() bool { return flat(cx) },
		Then: func(*core.Scope) core.Node { return Miniature(model, 56, 56) },
		Else: func(cx *core.Scope) core.Node {
			source := Artwork(model)
			var img core.Node = core.View{}
			if source.Data != nil {
				img = core.Image{Source: source, ResizeMode: core.Contain, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}}
			}
			return core.View{
				Style: core.Style{JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x55ebcf, .42), core.RGBA(0x55ebcf, .22), core.Transparent, core.Transparent)}},
				StyleFunc: func() core.Style {
					win := cx.Env().Window()
					size := min(core.Points(328), win.Width*.58, win.Height*.35)
					return core.Style{Width: core.Pt(size), Height: core.Pt(size)}
				},
				Children: []core.Node{
					core.Canvas{Style: core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}, Draw: drawDial},
					img,
				},
			}
		},
	}
}

func drawDial(d *core.Drawing, s core.Size) {
	r := float32(s.Width) * .5
	d.Save().Translate(r, r)
	gilt := Gilt()
	tickColor := core.RGBA(0x7ee2cf, .86)
	d.SetStrokeColor(ui.Alpha(gilt, .62)).SetLineWidth(1)
	for _, a := range [3]float32{.74, .88, .94} {
		d.BeginPath().Arc(0, 0, r*a, 0, 2*math.Pi, false).Stroke()
	}
	// Batch all 60 non-cardinal ticks into one path and all 4 cardinal diamonds into one path, avoiding 64 Rotate ops.
	outer := r * .94
	inner := outer - 4
	d.SetStrokeColor(tickColor).SetLineWidth(2).BeginPath()
	for i := range 64 {
		if i%16 == 0 {
			continue
		}
		sc := dialSinCos[i]
		d.MoveTo(sc[0]*outer, -sc[1]*outer).LineTo(sc[0]*inner, -sc[1]*inner)
	}
	d.Stroke()
	card := r * .91
	d.SetFillColor(gilt).BeginPath()
	addDiamondPath(d, 0, -card, 6)
	addDiamondPath(d, card, 0, 6)
	addDiamondPath(d, 0, card, 6)
	addDiamondPath(d, -card, 0, 6)
	d.Fill()
	d.Restore()
}
