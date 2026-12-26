package thread

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	uiterm "github.com/nsgo-dev/nsgo/ui/terminal"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// terminalKeys answer a program without the keyboard. While it is up the terminal's own bar has the keys it lacks (terminalBar).
var terminalKeys = []struct{ name, label, seq string }{
	{"enter", "↵", "\r"}, {"escape", "Esc", "\x1b"}, {"interrupt", "Ctrl C", "\x03"}, {"tab", "Tab", "\t"},
	{"up", "↑", "\x1b[A"}, {"down", "↓", "\x1b[B"}, {"left", "←", "\x1b[D"}, {"right", "→", "\x1b[C"},
}

// terminalBar are the keys over the keyboard, where Control and Alt hold for the next key.
var terminalBar = []string{"escape", "tab", "ctrl", "alt", "up", "down", "left", "right", "|", "~", "/", "-"}

// phoneTerminal is the workspace's terminals, one at a time. The keyboard comes up when the user taps into one, not before.
type phoneTerminal struct {
	app        *state.AppState
	colors     phone.Colors
	menu, find *core.Signal[bool]
	naming     *core.Signal[bool]
	name       *core.Signal[string]
	killing    *core.Signal[bool]
	// view is the terminal on screen, and typing whether its keyboard is up.
	view   *terminal.Ref
	typing *core.Signal[bool]
}

func phoneTerminalPage(cx *core.Scope, app *state.AppState) core.Node {
	flag := func() *core.Signal[bool] { return core.NewSignal(cx, false) }
	t := &phoneTerminal{app: app, colors: phone.ColorsOf(cx), menu: flag(), find: flag(), naming: flag(), killing: flag(), name: core.NewSignal(cx, ""), view: &terminal.Ref{}, typing: flag()}
	attachTerminals(cx, app)
	return core.View{TestID: "pane-terminal", Style: phone.Fill, Children: []core.Node{
		toolHeader(cx, app, state.PaneTerminal,
			phone.IconButton{TestID: "btn-new-terminal", Icon: lucide.Plus, Label: reviewdata.Saying(cx, locales.TerminalNew), Disabled: func() bool { return !phone.Online(app) }, OnPress: app.CreateAndAttachTerminal},
			phone.IconButton{TestID: "terminal-more", Icon: lucide.Ellipsis, Label: reviewdata.Saying(cx, locales.WorkspaceHeaderMore), OnPress: func() { t.menu.Set(true) }},
		),
		phone.OfflineBar(cx, app),
		core.Show{When: func() bool { return len(app.Terminals.Get()) > 1 }, Then: func(cx *core.Scope) core.Node {
			return phoneStrip(cx, "terminal-tabs", core.EachFunc(app.Terminals.Get, func(i protocol.TerminalInfo) string { return i.ID }, workspace.EqualTerminalInfo, func(cx *core.Scope, i func() protocol.TerminalInfo, _ func() int) core.Node {
				id := core.Untracked(cx, i).ID
				return stripTab{TestID: "terminal-tab-" + id, Text: func() string { return i().Title }, On: func() bool { return app.ActiveTerminalID.Get() == id }, OnPress: func() { app.AttachTerminal(core.Untracked(cx, i)) }, Lead: workspace.TerminalActivityDot(cx, i)}
			}), nil)
		}},
		core.Show{When: func() bool { return t.find.Get() && app.ActiveTerminalID.Get() != "" }, Then: t.findBar},
		core.Show{When: t.live, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill, Children: []core.Node{t.screen(cx), t.keys(cx)}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill, Children: []core.Node{phone.EmptyList(cx, lucide.Terminal, reviewdata.Saying(cx, locales.PhThreadNoTerminal),
				phone.Button{TestID: "btn-start-terminal", Icon: lucide.Plus, Text: reviewdata.Saying(cx, locales.TerminalNew), Disabled: func() bool { return !phone.Online(app) }, OnPress: app.CreateAndAttachTerminal})}}
		}},
		t.sheets(cx),
	}}
}

// live reports whether the active terminal is attached (tracked).
func (t *phoneTerminal) live() bool {
	id := t.app.ActiveTerminalID.Get()
	t.app.ConnGen.Get()
	t.app.Terminals.Get()
	return id != "" && t.app.LiveTerminal(id) != nil
}

// title names the active terminal (tracked).
func (t *phoneTerminal) title() string {
	for _, i := range t.app.Terminals.Get() {
		if i.ID == t.app.ActiveTerminalID.Get() {
			return i.Title
		}
	}
	return ""
}

// keyFace is a key of either bar.
func (t *phoneTerminal) keyFace() core.Style {
	return core.Style{MinWidth: core.Pt(phone.Target), Height: core.Pt(phone.Target), Padding: core.Symmetric(0, 10), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}
}

func (t *phoneTerminal) barFill() core.Style {
	return core.Style{Background: t.colors.Surface(), BorderColors: core.EdgeColors{Top: t.colors.Line()}}
}

// screen is the active terminal. A new connection has a session of its own, which the view is built for again.
func (t *phoneTerminal) screen(cx *core.Scope) core.Node {
	app, colors := t.app, t.colors
	return core.View{TestID: "terminal-viewport", Style: phone.Fill, Children: []core.Node{
		core.Each(func() []string {
			return []string{fmt.Sprintf("%s:%d", app.ActiveTerminalID.Get(), app.ConnGen.Get())}
		}, func(key string) string { return key }, func(cx *core.Scope, _ func() string, _ func() int) core.Node {
			id := app.ActiveTerminalID.GetUntracked()
			lt := app.LiveTerminal(id)
			if lt == nil || lt.Session == nil {
				return nil
			}
			theme := terminal.DarkTheme()
			if !cx.Dark() {
				theme = terminal.LightTheme()
			}
			lost := func() {
				t.typing.Set(false)
				app.TerminalFocusLost(id)
			}
			cx.Cleanup(lost)
			// The button comes after the view, so that it can ask the view for its selection.
			return core.Group{uiterm.View{TestID: "terminal-view-" + id, Label: locales.TerminalInteractive(cx), Terminal: lt.Session, Theme: theme, Font: core.Font{Size: core.Points(app.CodeSize.Get())}, Ref: t.view, Style: phone.Fill,
				OnFocus: func() {
					t.typing.Set(true)
					app.TerminalFocusGained(id)
				}, OnBlur: lost,
				KeyBarKeys: terminalBar, KeyBarStyle: core.Style{Padding: core.Edges{Right: phone.Target}, Height: core.Pt(46), Borders: core.Edges{Top: 1}}, KeyBarStyleFunc: t.barFill,
				KeyStyle: t.keyFace().Merge(core.Style{BorderWidth: 0, Margin: core.Edges{}, CornerRadius: 0, FontSize: 15}), KeyStyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), Color: colors.Text()} },
				KeyOnStyle: core.Style{CornerRadius: 10}, KeyOnStyleFunc: func() core.Style { return core.Style{Background: colors.AccentFill(), Color: colors.OnAccent()} },
			}, core.Show{When: t.view.Selected, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(8), Right: core.Pt(8)}, Children: []core.Node{
					phone.Button{TestID: "btn-terminal-quote", Icon: lucide.TextQuote, Text: reviewdata.Saying(cx, locales.ComposerQuote), OnPress: func() { t.quote(id) }},
				}}
			}}}
		}),
		core.Show{When: t.typing.Get, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(0), Bottom: core.Pt(0)}, StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
				phone.IconButton{TestID: "terminal-keyboard-hide", Icon: lucide.ChevronDown, Label: reviewdata.Saying(cx, locales.PhThreadKeyboard), OnPress: cx.DismissKeyboard},
			}}
		}},
	}}
}

// quote adds what is selected in terminal id to the message.
func (t *phoneTerminal) quote(id string) {
	for _, i := range t.app.Terminals.GetUntracked() {
		if i.ID == id {
			t.app.QuoteTerminal(i, t.view.SelectedText())
		}
	}
}

// keys are the keys at the page's foot while the keyboard is away, led by the one that brings it up.
func (t *phoneTerminal) keys(cx *core.Scope) core.Node {
	colors := t.colors
	send := func(seq string) {
		if lt := t.app.LiveTerminal(t.app.ActiveTerminalID.GetUntracked()); lt != nil && lt.Conn != nil {
			go func() { _, _ = lt.Conn.Write([]byte(seq)) }()
		}
	}
	return core.Show{When: func() bool { return !t.typing.Get() }, Then: func(cx *core.Scope) core.Node {
		keys := make([]core.Node, len(terminalKeys))
		for i, k := range terminalKeys {
			keys[i] = base.Button{TestID: "terminal-key-" + k.name, Label: k.label, Disabled: func() bool { return !phone.Online(t.app) }, OnPress: func(core.PressEvent) { send(k.seq) }, Style: t.keyFace(), StyleFunc: phone.Pressed(cx), Children: []core.Node{
				phone.Label(func() string { return k.label }, phone.TypeMonoName, colors.Text, 1),
			}}
		}
		return core.View{TestID: "terminal-keys", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(46), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: t.barFill, Children: []core.Node{
			phone.IconButton{TestID: "terminal-keyboard", Icon: lucide.Keyboard, Label: reviewdata.Saying(cx, locales.PhThreadKeyboard), Tint: colors.Text, OnPress: t.view.Focus},
			core.Scroll{Behavior: phone.Typing, Horizontal: true, HideIndicator: true, Style: phone.Grow, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row}, Children: keys}}},
		}}
	}}
}

func (t *phoneTerminal) findBar(cx *core.Scope) core.Node {
	search := workspace.NewTerminalSearch(cx, t.app)
	return phone.Find{ID: "terminal-find", Value: search.Query.Get, OnChange: search.Set, Placeholder: reviewdata.Saying(cx, locales.TerminalFind),
		At: func() string { return workspace.MatchAt(search.Status.Get().Selected, search.Status.Get().Total) }, None: func() bool { return search.Status.Get().Total == 0 },
		Prev: func() { search.Step(true) }, Next: func() { search.Step(false) }, Close: func() { search.End(); t.find.Set(false) }}
}

func (t *phoneTerminal) sheets(cx *core.Scope) core.Node {
	app := t.app
	active := func() bool { return app.ActiveTerminalID.Get() != "" }
	row := func(id string, icon phone.Icon, text func(*core.Scope) string, press func()) phone.ActionRow {
		return closing(t.menu, phone.ActionRow{TestID: id, Icon: icon, Text: reviewdata.Saying(cx, text), Disabled: func() bool { return !active() }, OnPress: press})
	}
	kill := row("btn-kill-terminal", lucide.Trash, locales.TerminalKill, func() { t.killing.Set(true) })
	kill.Danger = true
	return core.Group{
		phone.Sheet{TestID: "terminal-menu", Open: t.menu.Get, OnClose: func() { t.menu.Set(false) }, Title: reviewdata.Saying(cx, locales.PaneTerminal), NoTitle: true, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Actions(cx,
					row("btn-terminal-find", lucide.Search, locales.TerminalFind, func() { t.find.Set(true) }),
					row("btn-terminal-rename", lucide.Pencil, locales.TerminalRename, func() {
						t.name.Set(core.Untracked(cx, t.title))
						t.naming.Set(true)
					}),
					kill,
				),
				core.Show{When: func() bool { return len(app.TerminalProfiles()) > 1 }, Then: func(cx *core.Scope) core.Node {
					return core.View{Children: []core.Node{
						phone.SectionHeader(cx, reviewdata.Saying(cx, locales.TerminalNewFromProfile), nil),
						core.Each(app.TerminalProfiles, func(p protocol.TerminalProfile) string { return p.ID }, func(cx *core.Scope, p func() protocol.TerminalProfile, _ func() int) core.Node {
							id := core.Untracked(cx, p).ID
							return core.Group{closing(t.menu, phone.ActionRow{TestID: "terminal-profile-" + id, Icon: lucide.Terminal, Text: func() string { return workspace.ProfileLabel(p()) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { app.CreateAndAttachTerminalWithProfile(id) }}), phone.Hairline(cx, 50)}
						}),
					}}
				}},
			}
		})}},
		nameSheet(cx, "terminal-rename", t.naming, locales.TerminalRename, t.name, locales.ActionRename, func() {
			t.naming.Set(false)
			app.RenameTerminal(app.ActiveTerminalID.GetUntracked(), t.name.GetUntracked())
		}),
		phoneConfirm(cx, "terminal-kill", t.killing, func(cx *core.Scope) string { return locales.ResourcesEndTitle(cx, t.title()) }, locales.TerminalKill, func() { app.KillTerminal(app.ActiveTerminalID.GetUntracked()) }),
	}
}

// attachTerminals attaches an existing terminal or launches a fresh shell when the user enters a workspace's Terminal pane.
func attachTerminals(cx *core.Scope, app *state.AppState) {
	autoStartedWS := core.NewSignal(cx, "")
	cx.Effect(func() {
		_ = app.ConnGen.Get()
		ws := app.SelectedWorkspace()
		allTerms := app.Terminals.Get()
		activeID := app.ActiveTerminalID.Get()
		cx.Untrack(func() {
			if ws == nil {
				return
			}
			// Terminals of the workspace shown before the list reloads are not this workspace's.
			terms := make([]protocol.TerminalInfo, 0, len(allTerms))
			for _, t := range allTerms {
				if t.WorkspaceID == "" || t.WorkspaceID == ws.ID {
					terms = append(terms, t)
				}
			}
			if len(terms) > 0 {
				target := terms[0]
				for _, t := range terms {
					if t.ID == activeID {
						target = t
						break
					}
				}
				if app.LiveTerminal(target.ID) == nil {
					app.AttachTerminal(target)
				} else if activeID == "" {
					app.ActiveTerminalID.Set(target.ID)
				}
				return
			}
			if autoStartedWS.GetUntracked() != ws.ID {
				autoStartedWS.Set(ws.ID)
				// A workspace created with a terminal launch target starts that profile's terminal.
				profileID, _ := app.TakeTerminalLaunchProfile()
				app.CreateAndAttachTerminalWithProfile(profileID)
			}
		})
	})

	// Looking at a terminal clears its finished or needs-input attention.
	cx.Effect(func() {
		id := app.ActiveTerminalID.Get()
		cx.Untrack(func() { app.FocusTerminal(id) })
	})
}
