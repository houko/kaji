// Package pet is the desktop pet: one of the Studio's own characters in a small see-through window over the other apps, acting out what the agents are doing.
package pet

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Characters are who the pet can be, by their names in the Studio's art.
var Characters = [...]string{"mira", "ken", "luna", "scout", "maker", "pilot", "ceo"}

// Character is a saved choice, or the first character for one there is no art of.
func Character(id string) string {
	if slices.Contains(Characters[:], id) {
		return id
	}
	return Characters[0]
}

// CharacterName is a character's name in the app's language.
func CharacterName(cx *core.Scope, id string) string {
	switch id {
	case "ken":
		return "Ken"
	case "luna":
		return "Luna"
	case "scout":
		return locales.PetScout(cx)
	case "maker":
		return locales.PetMaker(cx)
	case "pilot":
		return locales.PetPilot(cx)
	case "ceo":
		return locales.PetCeo(cx)
	}
	return "Mira"
}

// Available reports whether this computer can show the pet (tracked): its window has to be see-through and stand where the user puts it, above the other windows. Wayland gives an app no say in the last two, and focuses the window as it shows, so there the pet is not offered.
func Available(cx *core.Scope) bool {
	caps := desktop.Capabilities(cx)
	return Supported && desktop.IsAvailable(cx) && caps.Transparent && caps.Place && caps.Level
}

// Run shows the pet while the setting is on, from cx, the scope of the app's main window, with which the pet closes. Its window is a panel that never takes the keyboard and does not keep the app from quitting; while the pet is off there is no window and nothing of it runs. reveal brings the page the app is on into view, which a click needs when that page was open already behind the map.
func Run(cx *core.Scope, app *state.AppState, reveal func()) {
	var window *desktop.Window
	on := core.NewMemo(cx, func() bool { return app.PetPref.Get() && !app.PetHidden.Get() && Available(cx) })
	cx.Effect(func() {
		if !on.Get() {
			window.Close()
			window = nil
			return
		}
		cx.Untrack(func() {
			window = open(cx, app, reveal)
			window.Show()
		})
	})
}

func open(cx *core.Scope, app *state.AppState, reveal func()) *desktop.Window {
	options := desktop.PanelOptions{Width: width, Height: height, Transparent: true, NoActivate: true, PointerEvents: desktop.WindowPointerPainted}
	if at, ok := place(app.PetPlace.Get(), cx.Env().Displays()); ok {
		options.Frame = desktop.WindowFrame{X: at.X, Y: at.Y, Move: true}
	}
	main := desktop.CurrentWindow(cx)
	return desktop.OpenPanel(cx, options, func(cx *core.Scope) core.Node {
		// On every Space, over other apps' full screen ones too, as an agent may ask from any of them.
		if desktop.CanSetWindowWorkspaces(cx) {
			desktop.SetWindowWorkspaces(cx, desktop.WindowWorkspacesAll)
		}
		return body(cx, app, main, reveal)
	})
}

func body(cx *core.Scope, app *state.AppState, main *desktop.Window, reveal func()) core.Node {
	status := watch(cx, app)
	out := core.NewMemo(cx, func() bool { return cx.Env().Lifecycle() == core.LifecycleBackground })
	dragging := new(bool)
	reach(cx, out, dragging)
	mood := core.NewMemo(cx, func() state.PetMood { return status.Get().Mood })
	who := core.NewMemo(cx, func() string { return Character(app.PetCharacter.Get()) })
	goTo := func(a state.PetAgent) {
		main.Focus()
		app.OpenPetAgent(a, reveal)
	}
	menu := func(at core.Point) {
		var items []desktop.MenuItem
		for _, a := range app.PetAgents(cx.WallTime()) {
			items = append(items, desktop.MenuItem{
				Label: a.Title, Subtitle: theme.AttentionLabel(cx, a.Kind), OnSelect: func() { goTo(a) },
				Icon: desktop.MenuIcon{SVG: theme.AttentionGlyph(a.Kind)(), Template: true},
			})
			if len(items) == 8 {
				break
			}
		}
		if len(items) > 0 {
			items = append(items, desktop.MenuItem{Separator: true})
		}
		desktop.PopupMenu(cx, append(items,
			desktop.MenuItem{Label: locales.PetHide(cx), OnSelect: func() { app.PetHidden.Set(true) }},
			desktop.MenuItem{Label: locales.PetSettings(cx), OnSelect: func() {
				main.Focus()
				app.OpenSetting("appearance.desktop-pet")
				reveal()
			}},
		), at, nil)
	}
	return core.View{
		TestID: "desktop-pet",
		Role:   core.RoleButton,
		LabelFunc: func() string {
			s := status.Get()
			label := CharacterName(cx, who.Get()) + ", " + theme.AttentionLabel(cx, kindOf(s))
			if s.Mood != state.PetIdle && s.Target.Title != "" {
				label += ", " + s.Target.Title
			}
			return label
		},
		// Only the pixels of the character and the badge take the pointer, so a click beside them reaches what is below the window.
		PointerEvents: core.PointerEventsBoxNone,
		Style:         core.Style{Width: core.Pt(width), Height: core.Pt(height), Overflow: core.Hidden},
		OnPress:       func(core.PressEvent) { goTo(status.GetUntracked().Target) },
		OnContextMenu: func(e core.ContextMenuEvent) { menu(e.PagePosition) },
		OnPan:         drag(cx, app, dragging),
		Children: []core.Node{
			sprite(cx, who, mood, out),
			core.Show{When: func() bool { return mood.Get() >= state.PetWaiting }, Then: func(cx *core.Scope) core.Node { return badge(cx, status) }},
		},
	}
}

func kindOf(s state.PetStatus) state.AttentionKind {
	if s.Mood == state.PetIdle {
		return state.AttentionIdle
	}
	return s.Target.Kind
}

// watch reads the status as the agents change, and once more when the mood changes by itself.
func watch(cx *core.Scope, app *state.AppState) *core.Memo[state.PetStatus] {
	due := core.NewSignal(cx, 0)
	status := core.NewMemo(cx, func() state.PetStatus {
		due.Get()
		return app.PetStatus(cx.WallTime())
	})
	cx.Effect(func() {
		// The timer runs on a clock of its own. When the wall clock was set back meanwhile it comes too early and the status stays the same, so due arms the next one.
		due.Get()
		if until := status.Get().Until; !until.IsZero() {
			cx.AfterFunc(max(until.Sub(cx.WallTime()), time.Millisecond), func() { due.Set(due.GetUntracked() + 1) })
		}
	})
	return status
}

// badge says the mood in the app's own attention glyph, for whoever does not know the poses.
func badge(cx *core.Scope, status *core.Memo[state.PetStatus]) core.Node {
	return core.View{
		TestID: "desktop-pet-badge",
		Style: core.Style{Position: core.Absolute, Top: core.Pt(12), Right: core.Pt(24), Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 14,
			BorderWidth: 2, BorderColor: core.RGB(0xffffff), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		StyleFunc: func() core.Style {
			return core.Style{Background: theme.AttentionColor(kindOf(status.Get()), false, core.RGB(0x6b7280))}
		},
		Children: []core.Node{core.Dynamic(func(*core.Scope) core.Node {
			return core.Icon{SVG: theme.AttentionGlyph(kindOf(status.Get()))(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: core.RGB(0xffffff)}}
		})},
	}
}

// part names one sprite sheet.
type part struct {
	who  string
	mood state.PetMood
}

// swapAfter is how long a clip may keep the one before it on screen while its sheet decodes.
const swapAfter = 500 * time.Millisecond

// sprite plays the mood's clip. A timer moves the sheet from frame to frame and nothing draws between them, nor at all while the window is out of sight or motion is reduced.
func sprite(cx *core.Scope, who *core.Memo[string], mood *core.Memo[state.PetMood], out *core.Memo[bool]) core.Node {
	want := core.NewMemo(cx, func() part { return part{who.Get(), mood.Get()} })
	shown := core.NewSignal(cx, want.GetUntracked())
	frame := core.NewSignal(cx, 0)
	// The clip before stays until the next one has decoded, as an image shows nothing while it loads.
	show := func(p part) {
		if want.GetUntracked() == p {
			shown.Set(p)
		}
	}
	cx.Effect(func() {
		if p := want.Get(); p != shown.GetUntracked() {
			cx.AfterFunc(swapAfter, func() { show(p) })
		}
	})
	cx.Effect(func() {
		c := clips[shown.Get().mood]
		if cx.Env().ReduceMotion() {
			frame.Set(c.still)
			return
		}
		frame.Set(0)
		if out.Get() {
			return
		}
		at, loop := 0, 0
		var step func()
		wait := func(d time.Duration) { cx.AfterFunc(d, step) }
		step = func() {
			var d time.Duration
			var more bool
			at, loop, d, more = c.after(at, loop)
			frame.Set(at)
			if more {
				wait(d)
			}
		}
		wait(c.pace)
	})
	return core.Each(func() []part {
		if s, w := shown.Get(), want.Get(); s != w {
			return []part{s, w}
		}
		return []part{shown.Get()}
	}, func(p part) part { return p }, func(cx *core.Scope, item func() part, _ func() int) core.Node {
		p := core.Untracked(cx, item)
		c := clips[p.mood]
		return core.Image{
			TestID: "desktop-pet-" + p.who + "-" + c.name, ElementsHidden: true, HitTestAlpha: .1,
			Source: core.ImageSource{Data: sheet(p.who, c.name)}, ResizeMode: core.Contain,
			OnLoad: func(core.Size) { show(p) },
			Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Width: core.Pt(width * core.Points(c.frames)), Height: core.Pt(height)},
			StyleFunc: func() core.Style {
				if shown.Get() != p {
					return core.Style{Opacity: core.Alpha(0)}
				}
				return core.Style{Transform: core.Transform{TranslateX: -width * core.Points(frame.Get())}}
			},
		}
	})
}

// nearBy is how far from the window the pointer already counts as near, which gives a hand on its way to the pet time to arrive.
const nearBy core.Points = 48

// reach has the window hit-test its pixels only while the pointer is near. A window that takes the pointer where it is painted looks 60 times a second whether anyone is there, which costs more than all of the pet's drawing (NSGo internal/platform/macos/windowpointer.go, passInterval). Far from the pointer it takes none, and out of sight it does not look either.
func reach(cx *core.Scope, out *core.Memo[bool], dragging *bool) {
	mode := desktop.WindowPointerPainted
	set := func(m desktop.WindowPointerEvents) {
		if m != mode {
			mode = m
			desktop.SetWindowPointerEvents(cx, m)
		}
	}
	cx.Effect(func() {
		if out.Get() {
			set(desktop.WindowPointerNone)
			return
		}
		looking := true
		cx.Cleanup(func() { looking = false })
		var look func()
		look = func() {
			desktop.CursorPoint(cx, func(at core.Point, ok bool) {
				if !looking {
					return
				}
				d := distance(core.Untracked(cx, func() core.WindowFrame { return desktop.Frame(cx) }), at)
				if ok && !*dragging && d > nearBy {
					set(desktop.WindowPointerNone)
				} else {
					set(desktop.WindowPointerPainted)
				}
				// Where nothing says where the pointer is, the window goes on finding out by itself.
				if ok {
					cx.AfterFunc(lookAgain(d), look)
				}
			})
		}
		look()
	})
}

// distance is how far at is from the window, 0 on it and for a window whose frame is unknown.
func distance(f core.WindowFrame, at core.Point) core.Points {
	if f.Width <= 0 {
		return 0
	}
	dx := max(f.X-at.X, at.X-f.X-f.Width, 0)
	dy := max(f.Y-at.Y, at.Y-f.Y-f.Height, 0)
	return core.Points(math.Hypot(float64(dx), float64(dy)))
}

// lookAgain is when reach looks for the pointer next: the further it is, the longer it takes to come, and one that is here may stay a while.
func lookAgain(d core.Points) time.Duration {
	if d <= nearBy {
		return 500 * time.Millisecond
	}
	return min(max(time.Duration(d/1500*core.Points(time.Second)), 120*time.Millisecond), time.Second)
}

// drag moves the window with the pointer and keeps where it was let go. The window also comes back onto a screen when the one it stood on goes.
func drag(cx *core.Scope, app *state.AppState, dragging *bool) func(core.PanEvent) {
	var at, from state.PetPlace
	var grab core.Point
	move := func(to state.PetPlace) {
		if to != at {
			at = to
			desktop.SetWindowFrame(cx, desktop.WindowFrame{X: at.X, Y: at.Y, Move: true})
		}
	}
	cx.Effect(func() {
		if p, ok := place(app.PetPlace.Get(), cx.Env().Displays()); ok {
			move(p)
		}
	})
	return func(e core.PanEvent) {
		*dragging = e.Phase == core.GestureBegan || e.Phase == core.GestureChanged
		if e.Phase == core.GestureBegan {
			// The pan begins some points after the press, which the window catches up on.
			from, grab = at, core.Point{X: e.ScreenPosition.X - e.Translation.X, Y: e.ScreenPosition.Y - e.Translation.Y}
		}
		to := state.PetPlace{X: from.X + e.ScreenPosition.X - grab.X, Y: from.Y + e.ScreenPosition.Y - grab.Y, Moved: true}
		switch e.Phase {
		case core.GestureEnded:
			if p, ok := place(to, core.Untracked(cx, cx.Env().Displays)); ok {
				to = p
			}
			move(to)
			_ = app.PetPlace.Set(to)
		case core.GestureCancelled:
			move(from)
		default:
			move(to)
		}
	}
}

// place is where the window goes for a saved place: into the part of the nearest screen that menu bar, Dock and taskbar leave free, or the bottom right corner of the main screen's for a pet nobody has moved. It is false while the screens are unknown.
func place(saved state.PetPlace, displays []core.DisplayInfo) (state.PetPlace, bool) {
	if len(displays) == 0 {
		return saved, false
	}
	free := func(d core.DisplayInfo) core.Bounds {
		if d.VisibleFrame.Size.Width > 0 && d.VisibleFrame.Size.Height > 0 {
			return d.VisibleFrame
		}
		return d.Frame
	}
	clamp := func(b core.Bounds, p state.PetPlace) state.PetPlace {
		p.X = max(b.Origin.X, min(p.X, b.Origin.X+b.Size.Width-width))
		p.Y = max(b.Origin.Y, min(p.Y, b.Origin.Y+b.Size.Height-height))
		return p
	}
	if !saved.Moved {
		main := displays[max(slices.IndexFunc(displays, func(d core.DisplayInfo) bool { return d.Main }), 0)]
		b := free(main)
		return clamp(b, state.PetPlace{X: b.Origin.X + b.Size.Width - width - 12, Y: b.Origin.Y + b.Size.Height - height}), true
	}
	best, least := saved, core.Points(-1)
	for _, d := range displays {
		p := clamp(free(d), saved)
		if dx, dy := p.X-saved.X, p.Y-saved.Y; least < 0 || dx*dx+dy*dy < least {
			best, least = p, dx*dx+dy*dy
		}
	}
	return best, true
}
