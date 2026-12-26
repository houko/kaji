package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// headerRun runs and stops the workspace's scripts: a button for the one that runs the project (state.MainScript), one that opens a service in the browser once it answers, and a menu of all scripts. A workspace without scripts has none of them.
func headerRun(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	scripts := app.ScriptRuns.Get
	name := func() string { st, _ := app.MainScript(); return st.Name }
	running := func() bool { st, _ := app.MainScript(); return st.Running }
	label := func() string {
		if running() {
			return locales.ScriptsStopNamed(cx, name())
		}
		return locales.ScriptsRunNamed(cx, name())
	}
	// A service is ready when its probe has succeeded; other scripts open no port that anything looks at.
	port := func() int {
		if st, _ := app.MainScript(); st.Running && st.Health == protocol.ScriptHealthHealthy {
			return st.Port
		}
		return 0
	}
	button := func(id string, icon func() *core.SVG, label, tooltip func() string, press func()) core.Node {
		return motion.IconButton{TestID: id, Icon: icon, Size: 28, LabelFunc: label, Tooltip: tooltip, OnPress: press}
	}
	withKey := func() string {
		if key := shortcuts.Display(cx, app.Shell.ShortcutCombo("script.main.toggle")); key != "" {
			return locales.ShortcutTooltip(cx, label(), key)
		}
		return label()
	}
	toggle := func() {
		cx.Untrack(func() {
			if st, ok := app.MainScript(); ok {
				app.ToggleScript(st)
			}
		})
	}
	has := func() bool { _, ok := app.MainScript(); return ok }
	return core.Show{When: func() bool { return len(scripts()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "ws-run-controls", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Show{When: has, Then: func(cx *core.Scope) core.Node {
				return core.Show{When: running,
					Then: func(cx *core.Scope) core.Node { return button("ws-run", lucide.Square, label, withKey, toggle) },
					Else: func(cx *core.Scope) core.Node { return button("ws-run", lucide.Play, label, withKey, toggle) },
				}
			}},
			core.Show{When: func() bool { return port() > 0 }, Then: func(cx *core.Scope) core.Node {
				at := func() string { return fmt.Sprintf("127.0.0.1:%d", port()) }
				open := func() string { return locales.ScriptsOpenBrowser(cx, at()) }
				return button("ws-run-open", lucide.Globe, open, open, func() { app.OpenURLInBrowser("http://" + core.Untracked(cx, at)) })
			}},
			motion.Menu{
				Open: open.Get, OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				LabelFunc: func() string { return locales.PaneScripts(cx) },
				Face: headerMenuFace(cx, "ws-run-menu", func() *core.SVG {
					if has() {
						return lucide.ChevronDown()
					}
					return lucide.Play()
				}, nil, nil),
				Children: []core.Node{
					core.EachFunc(scripts, func(st protocol.ScriptStatus) string { return fmt.Sprint(st.ScriptID, st.Running) }, workspace.EqualScriptStatus, func(cx *core.Scope, item func() protocol.ScriptStatus, _ func() int) core.Node {
						st := core.Untracked(cx, item)
						text, icon := locales.ScriptsRunNamed, lucide.Play
						if st.Running {
							text, icon = locales.ScriptsStopNamed, lucide.Square
						}
						return motion.MenuItem{TestID: "ws-run-" + st.ScriptID, TextFunc: func() string { return text(cx, st.Name) }, Icon: icon, OnSelect: func() {
							open.Set(false)
							app.ToggleScript(core.Untracked(cx, item))
						}}
					}),
					ui.MenuSeparator{},
					motion.MenuItem{TestID: "ws-run-scripts", TextFunc: func() string { return locales.PaneScripts(cx) }, Icon: lucide.ScrollText, OnSelect: func() {
						open.Set(false)
						app.ActivePane.Set(state.PaneScripts)
					}},
				},
			},
		}}
	}}
}
