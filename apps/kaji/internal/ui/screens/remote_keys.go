package screens

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// stickyModifiers are the modifiers held on the phone's key bar: a tap holds one for the next key or typed text, a second tap until it is tapped again.
type stickyModifiers struct {
	next, locked *core.Signal[[]string]
}

func newStickyModifiers(cx *core.Scope) stickyModifiers {
	return stickyModifiers{next: core.NewSignalFunc(cx, []string(nil), nil), locked: core.NewSignalFunc(cx, []string(nil), nil)}
}

func (m stickyModifiers) tap(mod string) {
	without := func(s []string) []string {
		return slices.DeleteFunc(slices.Clone(s), func(o string) bool { return o == mod })
	}
	next, locked := m.next.GetUntracked(), m.locked.GetUntracked()
	switch {
	case slices.Contains(locked, mod):
		m.locked.Set(without(locked))
	case slices.Contains(next, mod):
		m.next.Set(without(next))
		m.locked.Set(append(without(locked), mod))
	default:
		m.next.Set(append(without(next), mod))
	}
}

// take returns the modifiers for a key that goes out now, and lets go of those held for one.
func (m stickyModifiers) take() []string {
	held := slices.Concat(m.next.GetUntracked(), m.locked.GetUntracked())
	m.next.Set(nil)
	return held
}

func (m stickyModifiers) held(mod string) bool {
	return slices.Contains(m.next.Get(), mod) || slices.Contains(m.locked.Get(), mod)
}

// remoteShortcut is a key of the bar that presses a whole combination.
type remoteShortcut struct {
	id    string
	icon  func() *core.SVG
	label func(cx *core.Scope) string
	key   string
	mods  []string
}

// remoteShortcuts are the usual combinations of a host that runs os.
func remoteShortcuts(os string) []remoteShortcut {
	const meta, ctrl, alt, shift = protocol.RemoteModMeta, protocol.RemoteModCtrl, protocol.RemoteModAlt, protocol.RemoteModShift
	main, switcher := ctrl, alt
	redo, redoMods := "z", []string{ctrl, shift}
	switch os {
	case "darwin":
		main, switcher = meta, meta
		redoMods = []string{meta, shift}
	case "windows":
		redo, redoMods = "y", []string{ctrl}
	}
	out := []remoteShortcut{
		{"undo", lucide.Undo2, locales.RemoteDesktopUndo, "z", []string{main}},
		{"redo", lucide.Redo2, locales.RemoteDesktopRedo, redo, redoMods},
		{"cut", lucide.Scissors, locales.RemoteDesktopCut, "x", []string{main}},
		{"copy", lucide.Copy, locales.RemoteDesktopCopy, "c", []string{main}},
		{"paste", lucide.ClipboardPaste, locales.RemoteDesktopPaste, "v", []string{main}},
		{"select-all", lucide.SquareDashedText, locales.RemoteDesktopSelectAll, "a", []string{main}},
		{"switch-app", lucide.AppWindow, locales.RemoteDesktopSwitchApp, protocol.RemoteKeyTab, []string{switcher}},
	}
	switch os {
	case "darwin":
		out = append(out, remoteShortcut{"search", lucide.Search, locales.RemoteDesktopSearch, protocol.RemoteKeySpace, []string{meta}})
	case "windows":
		out = append(out, remoteShortcut{"search", lucide.Search, locales.RemoteDesktopSearch, "s", []string{meta}})
	}
	return out
}

// remoteKeyBar is the phone's keyboard: a field whose text is typed on the host, the usual shortcuts, the keys a phone keyboard lacks, more of them behind fn, and modifiers that hold for the next key.
func remoteKeyBar(cx *core.Scope, app *state.AppState, mods stickyModifiers, insets core.Edges) core.Node {
	rd := app.RemoteDesktop
	draft := core.NewSignal(cx, "")
	fn := core.NewSignal(cx, false)
	press := func(key string) {
		rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: key, Modifiers: mods.take()})
	}
	modifier := func(mod, label string) core.Node {
		return remoteKeyCap{id: "remote-desktop-mod-" + mod, label: label, on: func() bool { return mods.held(mod) }, locked: func() bool { return slices.Contains(mods.locked.Get(), mod) }, press: func() { mods.tap(mod) }}.node(cx)
	}
	key := func(id, label, k string) core.Node {
		return remoteKeyCap{id: "remote-desktop-key-" + id, label: label, press: func() { press(k) }}.node(cx)
	}
	// more shows other keys in the same place while fn is on.
	more := func(plain, behind core.Node) core.Node {
		return core.Show{When: fn.Get, Then: func(*core.Scope) core.Node { return behind }, Else: func(*core.Scope) core.Node { return plain }}
	}
	row := func(keys ...core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: keys}
	}
	strip := func(id string, keys []core.Node) core.Node {
		return core.Scroll{TestID: id, Horizontal: true, HideIndicator: true, Style: core.Style{Height: core.Pt(41), FlexShrink: core.NoShrink}, Children: []core.Node{row(keys...)}}
	}
	os := ""
	if cl := app.Client(); cl != nil {
		os = cl.ServerInfo().OS
	}
	var shortcuts, functions []core.Node
	for _, c := range remoteShortcuts(os) {
		shortcuts = append(shortcuts, remoteKeyCap{id: "remote-desktop-shortcut-" + c.id, icon: c.icon, labelFunc: func() string { return c.label(cx) }, width: 48,
			press: func() {
				rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: c.key, Modifiers: c.mods})
			}}.node(cx))
	}
	for i := range 12 {
		name := fmt.Sprintf("f%d", i+1)
		functions = append(functions, remoteKeyCap{id: "remote-desktop-key-" + name, label: fmt.Sprintf("F%d", i+1), width: 48, press: func() { press(name) }}.node(cx))
	}
	return core.View{
		TestID: "remote-desktop-keybar",
		StyleFunc: func() core.Style {
			return core.Style{Gap: 6, Padding: core.Edges{Top: 10, Bottom: insets.Bottom + 8, Left: insets.Left + 8, Right: insets.Right + 8},
				Background: remoteTheme(cx).KeyBar, CornerRadii: core.Corners{TopLeft: 16, TopRight: 16}}
		},
		Children: []core.Node{
			more(strip("remote-desktop-shortcuts", shortcuts), strip("remote-desktop-functions", functions)),
			row(
				remoteKeyCap{id: "remote-desktop-fn", label: "fn", on: fn.Get, press: func() { fn.Set(!fn.GetUntracked()) }}.node(cx),
				modifier(protocol.RemoteModMeta, "⌘"),
				modifier(protocol.RemoteModCtrl, "⌃"),
				modifier(protocol.RemoteModAlt, "⌥"),
				modifier(protocol.RemoteModShift, "⇧"),
				key("esc", "esc", protocol.RemoteKeyEscape),
				key("tab", "⇥", protocol.RemoteKeyTab),
			),
			more(row(
				key("left", "←", protocol.RemoteKeyLeft),
				key("up", "↑", protocol.RemoteKeyUp),
				key("down", "↓", protocol.RemoteKeyDown),
				key("right", "→", protocol.RemoteKeyRight),
				key("backspace", "⌫", protocol.RemoteKeyBackspace),
				key("enter", "⏎", protocol.RemoteKeyEnter),
			), row(
				key("home", "Home", protocol.RemoteKeyHome),
				key("pageup", "PgUp", protocol.RemoteKeyPageUp),
				key("pagedown", "PgDn", protocol.RemoteKeyPageDown),
				key("end", "End", protocol.RemoteKeyEnd),
				key("delete", "⌦", protocol.RemoteKeyDelete),
				key("enter", "⏎", protocol.RemoteKeyEnter),
			)),
			motion.Input{
				TestID:          "remote-desktop-type",
				Value:           draft.Get,
				OnChange:        draft.Set,
				PlaceholderFunc: func() string { return locales.RemoteDesktopTypePlaceholder(cx) },
				AutoFocus:       true,
				NoAutoCorrect:   true,
				Style:           core.Style{Height: core.Pt(40), Margin: core.Edges{Top: 4}, Padding: core.Symmetric(0, 14), FontSize: 15, CornerRadius: 10},
				StyleFunc: func() core.Style {
					c := remoteTheme(cx)
					return core.Style{Color: c.Text, PlaceholderColor: c.Dim, CaretColor: c.Accent, Background: c.Field, BorderColor: c.Field}
				},
				AutoCapitalize: core.AutoCapitalizeNone,
				ReturnKeyType:  core.ReturnKeySend,
				SubmitBehavior: core.SubmitBehaviorSubmit,
				OnSubmit: func(text string) {
					if text == "" {
						press(protocol.RemoteKeyEnter)
						return
					}
					if m := mods.take(); len(m) > 0 {
						// With a modifier held, each character is a shortcut (⌘C), not text.
						for _, r := range text {
							rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: string(r), Modifiers: m})
						}
					} else {
						rd.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: text})
					}
					draft.Set("")
				},
			},
		},
	}
}

// remoteKeyCap is a key of the key bar, with an icon or a label.
type remoteKeyCap struct {
	id        string
	label     string
	icon      func() *core.SVG
	labelFunc func() string // what the icon says
	// on, when set, fills the key while it holds, and locked marks it while it holds until it is tapped again.
	on, locked func() bool
	// width is a fixed one; without it keys share their row.
	width core.Points
	press func()
}

func (k remoteKeyCap) node(cx *core.Scope) core.Node {
	on := func() bool { return k.on != nil && k.on() }
	ink := func() core.Color {
		c := remoteTheme(cx)
		if on() {
			return c.OnAccent
		}
		return c.Text
	}
	var face core.Node
	if k.icon != nil {
		face = theme.Icon(k.icon, 18, ink)
	} else {
		size := core.Points(16)
		if len(k.label) > 3 {
			size = 13
		}
		face = theme.Text(k.label, size, ui.Medium, ink)
	}
	view := core.View{
		TestID:    k.id,
		Role:      core.RoleButton,
		Label:     k.label,
		LabelFunc: k.labelFunc,
		Style:     core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
		OnPress:   func(core.PressEvent) { k.press() },
		StyleFunc: func() core.Style {
			c := remoteTheme(cx)
			s := core.Style{Height: core.Pt(40), CornerRadius: 8, Background: c.Key, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
				Shadows: []core.BoxShadow{{Offset: core.Point{Y: 1}, Color: c.KeyShadow}}, Pressed: &core.Style{Background: c.KeyPressed}}
			if k.width > 0 {
				s.Width = core.Pt(k.width)
			} else {
				s.FlexGrow, s.FlexBasis = 1, core.Pt(0)
			}
			if on() {
				s.Background = c.Accent
			}
			return s
		},
		Children: []core.Node{face},
	}
	if k.on != nil {
		view.Selected = k.on
	}
	if k.locked != nil {
		view.Children = append(view.Children, core.Show{When: k.locked, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: k.id + "-locked", StyleFunc: func() core.Style {
				return core.Style{Position: core.Absolute, Bottom: core.Pt(5), Width: core.Pt(14), Height: core.Pt(2), CornerRadius: 1, Background: remoteTheme(cx).OnAccent}
			}}
		}})
	}
	return view
}
