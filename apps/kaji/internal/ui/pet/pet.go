//go:build !js && !ios && !android

package pet

import (
	"time"

	"github.com/nsgo-dev/nsgo-pet/pet"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uiserver"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// The size a character shows at, as its pet.json has it.
const (
	width  core.Points = 170
	height core.Points = 200
)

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
	main := desktop.CurrentWindow(cx)
	return desktop.OpenPanel(cx, options, func(cx *core.Scope) core.Node {
		return body(cx, app, main, reveal)
	})
}

func body(cx *core.Scope, app *state.AppState, main *desktop.Window, reveal func()) core.Node {
	uiserver.Window(cx)
	status := watch(cx, app)
	goTo := func(a state.PetSession) {
		main.Focus()
		app.OpenPetSession(a, reveal)
	}
	press := func() { goTo(status.GetUntracked().Target) }
	menu := func() []core.MenuItem {
		var items []core.MenuItem
		for _, a := range app.PetSessions(cx.WallTime()) {
			items = append(items, core.MenuItem{
				Label: a.Title, Subtitle: theme.AttentionLabel(cx, a.Kind), OnSelect: func() { goTo(a) },
				Icon: desktop.MenuIcon{SVG: theme.AttentionGlyph(a.Kind)(), Template: true},
			})
			if len(items) == 8 {
				break
			}
		}
		if len(items) > 0 {
			items = append(items, core.MenuItem{Separator: true})
		}
		return append(items,
			core.MenuItem{Label: locales.PetHide(cx), OnSelect: func() { app.PetHidden.Set(true) }},
			core.MenuItem{Label: locales.PetSettings(cx), OnSelect: func() {
				main.Focus()
				app.OpenSetting("appearance.desktop-pet")
				reveal()
			}},
		)
	}
	return core.View{
		TestID: "desktop-pet",
		// Only the pixels of the character and the badge take the pointer, so a click beside them reaches what is below the window.
		PointerEvents: core.PointerEventsBoxNone,
		Style:         core.Style{Width: core.Pt(width), Height: core.Pt(height), Overflow: core.Hidden},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				who := Character(app.PetCharacter.Get())
				var p *pet.Pet
				options := pet.Options{
					Window:  true,
					State:   func() string { return clips[status.Get().Mood] },
					Label:   func() string { return label(cx, who, status.Get()) },
					Menu:    menu,
					OnPress: press,
					OnPlace: func(at core.Point) {
						// Let go over the edge of the screen it comes back whole.
						p.PlaceAt(at)
						if err := app.PetPlace.Set(state.PetPlace{X: at.X, Y: at.Y, Moved: true}); err != nil {
							app.NotifyError(err.Error())
						}
					},
				}
				if at := app.PetPlace.GetUntracked(); at.Moved {
					options.Place = &core.Point{X: at.X, Y: at.Y}
				}
				p = pet.New(cx, packs()[who], options)
				cx.Untrack(p.Start)
				return p.View()
			}),
			core.Show{When: func() bool { return status.Get().Mood >= state.PetWaiting }, Then: func(cx *core.Scope) core.Node { return badge(cx, status, press, menu) }},
		},
	}
}

// clips are the clips of the characters' packs by mood.
var clips = [...]string{state.PetIdle: "idle", state.PetWorking: "working", state.PetWaiting: "waiting", state.PetDone: "done", state.PetFailed: "failed"}

// label says who the pet is and what it stands for.
func label(cx *core.Scope, who string, s state.PetStatus) string {
	text := CharacterName(cx, who) + ", " + theme.AttentionLabel(cx, kindOf(s))
	if s.Mood != state.PetIdle && s.Target.Title != "" {
		text += ", " + s.Target.Title
	}
	return text
}

func kindOf(s state.PetStatus) state.AttentionKind {
	if s.Mood == state.PetIdle {
		return state.AttentionIdle
	}
	return s.Target.Kind
}

// watch reads the status as the sessions change, and once more when the mood changes by itself.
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
func badge(cx *core.Scope, status *core.Memo[state.PetStatus], press func(), menu func() []core.MenuItem) core.Node {
	return core.View{
		TestID:        "desktop-pet-badge",
		OnPress:       func(core.PressEvent) { press() },
		OnContextMenu: func(e core.ContextMenuEvent) { desktop.PopupMenu(cx, menu(), e.PagePosition, nil) },
		Style: core.Style{Position: core.Absolute, Top: core.Pt(12), Right: core.Pt(24), Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 14,
			BorderWidth: 2, BorderColor: core.RGB(0xffffff), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		StyleFunc: func() core.Style {
			return core.Style{Background: theme.AttentionColor(kindOf(status.Get()), false, core.RGB(0x6b7280))}
		},
		Children: []core.Node{core.Icon{
			SVGFunc: func() *core.SVG { return theme.AttentionGlyph(kindOf(status.Get()))() },
			Style:   core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: core.RGB(0xffffff)},
		}},
	}
}
