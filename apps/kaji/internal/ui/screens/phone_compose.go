package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// PhoneCompose is what the compose key opens over any page (ShellUIState.ComposeOpen), for the person, agent or project ShellUIState.ComposeTo names. It keeps its text until the host has taken it.
func PhoneCompose(cx *core.Scope, app *state.AppState, s *PhoneStudio) core.Node {
	sh, h := app.Shell, app.Home
	// task is whether something asked for the workspace composer by name (HomeState.FocusDispatch).
	task := core.NewSignal(cx, false)
	order := func() bool {
		to := sh.ComposeTo.Get()
		return !task.Get() && sh.MobileTab() == state.MobileTabControl && to.Provider == "" && to.Project == ""
	}
	cx.Effect(func() {
		if h.FocusDispatch.Get() {
			cx.Untrack(func() { task.Set(true); sh.ComposeOpen.Set(true) })
		}
	})
	cx.Effect(func() {
		open, to := sh.ComposeOpen.Get(), sh.ComposeTo.Get()
		cx.Untrack(func() {
			switch {
			case !open:
				task.Set(false)
				sh.ComposeTo.Set(state.ComposeTarget{})
			case to.Project != "":
				h.SetProject(to.Project)
			}
		})
	})
	return core.Group{
		s.control.compose(cx, func() bool { return sh.ComposeOpen.Get() && order() }), s.control.recipient(cx),
		phoneComposer(cx, app, func() bool { return !order() }),
	}
}
