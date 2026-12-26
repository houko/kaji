package screens

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	quickTaskWidth = 720
	// quickTaskHeight leaves room below the bar for its menus and suggestions, which open inside the panel.
	quickTaskHeight = 520
)

// QuickTask registers the key of state.ActionQuickTask with the operating system and opens the panel it shows over any app: Home's dispatch bar, with the same draft, project and settings. Sending hides the panel and leaves the window as it is; a task that could not start brings the panel back with the reason and Retry.
func QuickTask(cx *core.Scope, app *state.AppState) {
	h, sh := app.Home, app.Shell
	ref := &core.Ref{}
	started := core.NewSignalFunc(cx, []string(nil), slices.Equal)
	var panel *desktop.Window
	panel = desktop.OpenPanel(cx, desktop.PanelOptions{
		Key: "quick-task", Width: quickTaskWidth, Height: quickTaskHeight, Transparent: true, HideOnBlur: true,
	}, func(pcx *core.Scope) core.Node {
		colors := ui.ColorsOf(pcx)
		pcx.OnKey("escape", func() { panel.Hide() })
		return core.View{
			TestID: "quick-task",
			// The space around the bar is see-through, so a press there is one outside the panel.
			OnPress: func(core.PressEvent) { panel.Hide() },
			Style:   core.Style{FlexGrow: 1, Padding: core.All(16)},
			StyleFunc: func() core.Style {
				if desktop.Transparent(pcx) {
					return core.Style{}
				}
				// A Linux desktop without a compositor shows nothing through a window, and white where it has no background.
				return core.Style{Background: colors.Surface()}
			},
			Children: []core.Node{
				core.View{
					Role: core.RoleGroup, LabelFunc: func() string { return locales.QuickTask(pcx) },
					OnPress: func(core.PressEvent) { ref.Focus() },
					Style:   core.Style{CornerRadius: 20, Shadows: []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 14, Color: core.RGBA(0x000000, .28)}}},
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Background()}
					},
					Children: []core.Node{dispatchBar(pcx, app, ref, true, false, func(bool) {
						if key, ok := h.DispatchQuick(); ok {
							started.Set(append(slices.Clone(started.GetUntracked()), key))
							panel.Hide()
						}
					})},
				},
			},
		}
	})
	if panel == nil {
		return
	}
	toggle := func() {
		if panel.Visible() {
			panel.Hide()
			return
		}
		panel.Show()
		cx.Post(ref.Focus)
	}
	sh.QuickTask.Set(toggle)
	cx.Cleanup(func() { sh.QuickTask.Set(nil) })

	cx.Effect(func() {
		combo := sh.ShortcutCombo(state.ActionQuickTask)
		if combo == "" {
			sh.SystemKeys.Set(nil)
			return
		}
		sh.SystemKeys.Set(map[string]*core.HotKey{state.ActionQuickTask: desktop.RegisterHotKey(cx, combo, func() { cx.Untrack(toggle) })})
	})

	// A task the panel sent is off its mind once its record is gone, and back in view when it failed.
	cx.Effect(func() {
		keys := started.Get()
		if len(keys) == 0 {
			return
		}
		var pending []string
		failed := false
		for _, r := range h.AllDispatches() {
			if !slices.Contains(keys, r.Key) {
				continue
			}
			if h.Running(r.Key) {
				pending = append(pending, r.Key)
			} else {
				failed = true
			}
		}
		cx.Untrack(func() {
			started.Set(pending)
			if failed {
				panel.Show()
			}
		})
	})
}

// systemShortcutProblem is why the key bound to a ScopeSystem action does not work, "" while it does.
func systemShortcutProblem(cx *core.Scope, app *state.AppState, id string) string {
	combo := app.Shell.ShortcutCombo(id)
	if combo == "" {
		return ""
	}
	switch app.Shell.SystemShortcutState(id) {
	case desktop.HotKeyTaken:
		return locales.ShortcutSystemTaken(cx, shortcuts.Display(cx, combo))
	case desktop.HotKeyUnsupported:
		return locales.ShortcutSystemUnsupported(cx, shortcuts.Display(cx, combo))
	}
	return ""
}
