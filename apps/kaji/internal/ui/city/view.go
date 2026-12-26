package city

import (
	"fmt"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

type icon = func() *core.SVG

var symbols = [count]icon{lucide.Flower2, lucide.Coffee, lucide.Gamepad2, lucide.Store, lucide.Headphones, lucide.Telescope}
var rgb = core.RGB
var dark = rgb(0x192843)
var paper = rgb(0xfff6e2)
var gold = rgb(0xffcf63)

func fixed(c core.Color) func() core.Color { return func() core.Color { return c } }

func button(id string, symbol icon, label string, visible bool, bg core.Color, act func()) core.Node {
	fg := fixed(dark)
	if bg == dark {
		fg = fixed(paper)
	}
	var children []core.Node
	if symbol != nil {
		children = append(children, theme.Icon(symbol, 19, fg))
	}
	if visible {
		children = append(children, theme.Textf(func() string { return label }, 14, ui.Semibold, fg))
	}
	return motion.Button{TestID: "city-" + id, LabelFunc: func() string { return label }, Style: core.Style{
		Background: bg, CornerRadius: 22, Direction: core.Row, Height: core.Pt(44), MinWidth: core.Pt(44), Padding: core.Symmetric(0, 12), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Hover: &core.Style{Opacity: core.Alpha(.84)}},
		OnPress: func(core.PressEvent) { act() }, Children: children}
}

var row = core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 7}
var cover = core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0)}

func modal(id string, children []core.Node) core.Node {
	style := cover
	style.Background = core.RGBA(0x0a142c, .65)
	style.JustifyContent = core.JustifyCenter
	style.AlignItems = core.AlignCenter
	return core.View{TestID: "city-" + id, Style: style, Children: []core.Node{
		core.Scroll{Style: core.Style{Width: core.Pct(94), MaxWidth: core.Pt(430), MaxHeight: core.Pct(88), Background: dark, CornerRadius: 28, Overflow: core.Hidden}, Children: []core.Node{
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Padding: core.All(16)}, Children: children},
		}},
	}}
}

// CampusLink connects the western street entrance to the desktop campus. Compact clients return to their console.
type CampusLink struct {
	Connect func(*scenemodel.Built) error
	Cross   func(Crossing)
	Arrival *Crossing
}

// View mounts its input, scenery and game state only while the city is open.
func View(cx *core.Scope, host string, back func(*core.Scope) string, leave func(), campus *CampusLink) core.Node {
	book := core.NewPersisted(cx, "kaji.city."+host, passport{}, core.PersistOptions{})
	panel := core.NewSignal(cx, street)
	night := core.NewSignal(cx, false)
	near := core.NewSignal(cx, cafe)
	w := walker{pos: vec{X: -5.4, Z: 5.45}, yaw: .39, tilt: .13, goal: street}
	if campus != nil && campus.Arrival != nil {
		w = campus.Arrival.walker()
	}
	view := core.NewSignal(cx, cameraView{})
	refresh := func() {
		c := view.GetUntracked()
		c.pos, c.yaw, c.tilt = w.pos, w.yaw, w.tilt
		view.Set(c)
		near.Set(w.facing())
		if panel.GetUntracked() != transit {
			panel.Set(inside(w.pos))
		}
	}
	closePanel := func() {
		if v := inside(w.pos); v != street {
			w = arrival(v)
		}
		panel.Set(street)
		refresh()
	}
	exit := func() {
		if panel.GetUntracked() != street {
			closePanel()
		} else {
			leave()
		}
	}
	cx.OnBackPress(func() bool { exit(); return true })
	keys := input.NewActions()
	for _, k := range []string{"a", "d", "w", "s", "q", "e", "m", "f"} {
		keys.Bind(k, input.Key(k))
	}
	keys.BindAxis("x", "a", "d")
	keys.BindAxis("z", "s", "w")
	keys.BindAxis("turn", "q", "e")
	keys.WatchKeys(cx)
	var clock float32
	enter := func() { w.visit(w.facing(), true) }
	loop := gameloop.Loop{Rate: 30, OnDemand: true, MatchDisplayToRate: true, AllowDisplaySleep: true, Update: func(dt time.Duration) {
		keys.Step()
		if keys.JustPressed("m") {
			exit()
			return
		}
		if panel.GetUntracked() == transit {
			return
		}
		if keys.JustPressed("f") {
			enter()
		}
		seconds := float32(dt.Seconds())
		reduced := cx.Env().ReduceMotion()
		if !reduced {
			clock += seconds
		}
		turn := float32(keys.Axis("turn"))
		if turn != 0 {
			w.cancel()
			w.yaw += turn * seconds * 1.9
		}
		w.step(seconds, float32(keys.Axis("x")), float32(keys.Axis("z")), reduced)
		if campus != nil && atCampus(w.pos) {
			campus.Cross(w.crossing())
			return
		}
		refresh()
	}}
	loop.Run(cx)
	motion.RestWhileAway(cx, &loop)
	var startYaw, startTilt float32
	pan := func(e core.PanEvent) {
		if panel.GetUntracked() == transit {
			return
		}
		if e.Phase == core.GestureBegan {
			startYaw, startTilt = w.yaw, w.tilt
			w.cancel()
		}
		factor := 2.6 / max(1, view.GetUntracked().height)
		w.yaw = startYaw - float32(e.Translation.X)*factor
		w.tilt = max(-1.2, min(1.2, startTilt+float32(e.Translation.Y)*factor))
		refresh()
	}
	canvas := core.Canvas{TestID: "city-street", Label: locales.CityTitle(cx), Style: cover,
		OnPress: func(e core.PressEvent) {
			if panel.GetUntracked() == transit {
				return
			}
			v := view.GetUntracked()
			if v.height <= 0 || v.width <= 0 {
				return
			}
			ray := w.camera(v.width/v.height).ScreenRay(float32(e.Position.X), float32(e.Position.Y), v.width, v.height)
			if inside(w.pos) == street && abs(ray.Dir.Z) > .001 {
				for i := range count {
					door := i.local(0, 0, 0)
					t := (door.Z - ray.Origin.Z) / ray.Dir.Z
					hit := ray.At(t)
					if t > 0 && abs(hit.X-door.X) < 5.5 && hit.Y > 0 && hit.Y < 9 {
						w.visit(i, true)
						return
					}
				}
			}
			w.ground(ray)
		},
		Draw: func(d *core.Drawing, size core.Size) {
			v := view.Get()
			if inside(v.pos) != street {
				return
			}
			vp, ok := v.viewProj()
			if !ok {
				return
			}
			for i := range count {
				x, y, vis := v.projectVP(vp, i.local(0, 5.24, .6))
				if !vis || y < 80 || y > v.height-75 {
					continue
				}
				title := names[i](cx)
				if book.Get().Wins[i] > 0 {
					title = "✓ " + title
				}
				plaque(d, title, x, y)
			}
		},
	}
	controls := func(cx *core.Scope) core.Node {
		top := row
		top.Position = core.Absolute
		top.Left, top.Right, top.Top = core.Pt(14), core.Pt(14), core.Pt(cx.Env().TitleBar().Top+12)
		top.PointerEvents = core.PointerEventsBoxNone
		bottom := row
		bottom.Position = core.Absolute
		bottom.Left, bottom.Right, bottom.Bottom = core.Pt(0), core.Pt(0), core.Pt(24)
		bottom.PointerEvents = core.PointerEventsBoxNone
		sun, label := lucide.Moon, locales.CityNight(cx)
		if night.Get() {
			sun, label = lucide.Sun, locales.CityDay(cx)
		}
		v := near.Get()
		return core.View{Style: core.Style{FlexGrow: 1, PointerEvents: core.PointerEventsBoxNone}, Children: []core.Node{
			core.View{Style: top, Children: []core.Node{
				button("back", lucide.ArrowLeft, back(cx), false, dark, leave),

				core.View{Style: core.Style{FlexGrow: 1, PointerEvents: core.PointerEventsNone}},
				button("tram", lucide.TramFront, fmt.Sprintf("%s  %d / %d", locales.CityTram(cx), book.Get().stamps(), count), true, dark, func() { panel.Set(transit) }),
				button("time", sun, label, false, paper, func() { night.Set(!night.GetUntracked()) }),
			}},
			core.View{Style: bottom, Children: []core.Node{
				button("prev", lucide.ChevronLeft, names[(v+count-1)%count](cx), false, dark, func() { w.visit((v+count-1)%count, false) }),
				button("enter", symbols[v], names[v](cx)+" · "+locales.CityEnter(cx), true, gold, enter),
				button("next", lucide.ChevronRight, names[(v+1)%count](cx), false, dark, func() { w.visit((v+1)%count, false) }),
			}},
		}}
	}
	return core.View{TestID: "city-scene", OnPan: pan, OnLayout: func(b core.Bounds) {
		c := view.GetUntracked()
		c.width, c.height = float32(b.Size.Width), float32(b.Size.Height)
		view.Set(c)
		refresh()
	}, Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Overflow: core.Hidden}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node { return render(cx, view, &clock, night.Get(), campus) }),
		canvas, core.Dynamic(func(cx *core.Scope) core.Node {
			switch v := panel.Get(); v {
			case street:
				return controls(cx)
			case transit:
				items := []core.Node{theme.Textf(func() string { return fmt.Sprintf("%s  %d / %d", locales.CityStamps(cx), book.Get().stamps(), count) }, 22, ui.Semibold, fixed(paper))}
				scores := book.Get()
				for i := range count {
					title := names[i](cx)
					if scores.Wins[i] > 0 {
						title += "  ✓ " + strconv.Itoa(scores.Wins[i])
					}
					items = append(items, button("stop-"+strconv.Itoa(int(i)), symbols[i], title, true, paper, func() {
						w = arrival(i)
						closePanel()
					}))
				}
				items = append(items, button("close", lucide.X, locales.CityStreet(cx), true, gold, closePanel))
				return modal("stops", items)
			default:
				return activity(cx, v, book, view, closePanel, enter)
			}
		}),
	}}
}

func plaque(d *core.Drawing, title string, x, y float32) {
	f := core.Font{Size: 15, Weight: core.FontWeightSemibold}
	width := d.TextMetrics(title, f).Width
	d.SetFillColor(core.RGBA(0x12223c, .9)).BeginPath().RoundRect(x-width/2-14, y-16, width+28, 32, 16).Fill()
	d.SetFillColor(paper).FillText(title, x-width/2, y+5, f)
}
