package city

import (
	"fmt"
	"strconv"
	"time"

	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

type icon = func() *core.SVG

var symbols = [count]icon{lucide.Flower2, lucide.Coffee, lucide.Gamepad2, lucide.Store, lucide.Headphones, lucide.Telescope}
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
		children = append(children, ui.Icon(symbol, 19, fg))
	}
	if visible {
		children = append(children, ui.Textf(func() string { return label }, 14, ui.Semibold, fg))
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

// View mounts its input, scenery and game state only while the city is open.
func View(cx *core.Scope, host string, back func(*core.Scope) string, leave func()) core.Node {
	book := core.NewPersisted(cx, "kaji.city."+host, passport{}, core.PersistOptions{})
	panel := core.NewSignal(cx, street)
	night := core.NewSignal(cx, false)
	near := core.NewSignal(cx, cafe)
	w := walk{point: cafe.door(), enter: street}
	closePanel := func() { panel.Set(street) }
	exit := func() {
		if panel.GetUntracked() != street {
			closePanel()
		} else {
			leave()
		}
	}
	cx.OnBackPress(func() bool { exit(); return true })
	keys := input.NewActions()
	for _, k := range []string{"a", "d", "w", "s", "e", "m"} {
		keys.Bind(k, input.Key(k))
	}
	keys.BindAxis("x", "a", "d")
	keys.WatchKeys(cx)
	frame := core.NewSignal(cx, 0)
	refresh := func() { frame.Set(frame.GetUntracked() + 1) }
	var cam camera
	var clock float32
	enter := func() {
		v := w.closest()
		if w.point == v.door() {
			w = walk{point: v.door(), enter: street}
			panel.Set(v)
			return
		}
		w.goTo(v.door(), v)
	}
	moving := false
	loop := gameloop.Loop{Rate: 24, OnDemand: true, MatchDisplayToRate: true, Update: func(dt time.Duration) {
		keys.Step()
		if keys.JustPressed("m") {
			exit()
			return
		}
		if panel.GetUntracked() != street {
			return
		}
		if keys.JustPressed("w") {
			w.goTo(point{max(-448, min(w.x, 448)), north}, street)
		}
		if keys.JustPressed("s") {
			w.goTo(point{max(-448, min(w.x, 448)), south}, street)
		}
		if keys.JustPressed("e") {
			enter()
		}
		reduced := cx.Env().ReduceMotion()
		old := w.point
		seconds := float32(dt.Seconds())
		if dest := w.step(seconds*340, float32(keys.Axis("x")), reduced); dest != street {
			panel.Set(dest)
		}
		moving = old != w.point
		near.Set(w.closest())
		if !reduced {
			clock += seconds
		}
		if moving || !reduced {
			refresh()
		}
	}}
	loop.Run(cx)
	canvas := core.Canvas{TestID: "city-street", Label: locales.CityTitle(cx), Style: cover,
		OnPress: func(e core.PressEvent) {
			if panel.GetUntracked() == street {
				cam.tap(&w, float32(e.Position.X), float32(e.Position.Y))
			}
		}, Draw: func(d *core.Drawing, size core.Size) {
			frame.Get()
			if size.Width <= 0 || size.Height <= 0 {
				return
			}
			width := float32(size.Width)
			cam = follow(width, float32(size.Height), w.point)
			art{d, night.Get()}.draw(cx, cam, width, clock, w.point, moving, book.Get())
		}}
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
				ui.Textf(func() string { return locales.CityTitle(cx) }, 19, ui.Semibold, fixed((art{night: night.Get()}).color(0x192843, 0xfff6e2))),
				core.View{Style: core.Style{FlexGrow: 1, PointerEvents: core.PointerEventsNone}},
				button("tram", lucide.TramFront, fmt.Sprintf("%s  %d / %d", locales.CityTram(cx), book.Get().stamps(), count), true, dark, func() { panel.Set(transit) }),
				button("time", sun, label, false, paper, func() { night.Set(!night.GetUntracked()) }),
			}},
			core.View{Style: bottom, Children: []core.Node{
				button("prev", lucide.ChevronLeft, names[(v+count-1)%count](cx), false, dark, func() { w.goTo(((v + count - 1) % count).door(), street) }),
				button("enter", symbols[v], names[v](cx)+" · "+locales.CityEnter(cx), true, gold, enter),
				button("next", lucide.ChevronRight, names[(v+1)%count](cx), false, dark, func() { w.goTo(((v + 1) % count).door(), street) }),
			}},
		}}
	}
	return core.View{TestID: "city-scene", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Overflow: core.Hidden}, Children: []core.Node{
		canvas, core.Dynamic(func(cx *core.Scope) core.Node {
			switch v := panel.Get(); v {
			case street:
				return controls(cx)
			case transit:
				items := []core.Node{ui.Textf(func() string { return fmt.Sprintf("%s  %d / %d", locales.CityStamps(cx), book.Get().stamps(), count) }, 22, ui.Semibold, fixed(paper))}
				scores := book.Get()
				for i := range count {
					title := names[i](cx)
					if scores.Wins[i] > 0 {
						title += "  ✓ " + strconv.Itoa(scores.Wins[i])
					}
					items = append(items, button("stop-"+strconv.Itoa(int(i)), symbols[i], title, true, paper, func() {
						w = walk{point: i.door(), enter: street}
						near.Set(i)
						refresh()
						closePanel()
					}))
				}
				items = append(items, button("close", lucide.X, locales.CityStreet(cx), true, gold, closePanel))
				return modal("stops", items)
			default:
				return activity(cx, v, book, closePanel)
			}
		}),
	}}
}
