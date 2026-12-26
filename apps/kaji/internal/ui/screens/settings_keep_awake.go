package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// keepAwakeRow picks whether the connected daemon keeps its computer awake: off, on, or while sessions run (Orca's Keep computer awake setting).
func keepAwakeRow(cx *core.Scope, app *state.AppState) core.Node {
	lc := app.Lifecycle
	unavailable := func() bool {
		st := lc.KeepAwake.Get()
		return st.Mode == "" || !st.Supported
	}
	return settingItem(cx, app, "daemon.keep-awake", motion.FormRow{
		TitleFunc: func() string { return locales.DaemonKeepAwake(cx) },
		DetailFunc: func() string {
			if app.ConnStatus.Get() != "connected" {
				return ""
			}
			st := lc.KeepAwake.Get()
			switch {
			case st.Error != "":
				return locales.DaemonKeepAwakeFailed(cx, st.Error)
			case st.Partial:
				return locales.DaemonKeepAwakePartial(cx)
			case st.Active:
				return locales.DaemonKeepAwakeActive(cx)
			}
			return ""
		},
		TestID: "settings-daemon-keep-awake-row",
		Control: motion.Select[protocol.KeepAwakeMode]{
			TestID: "settings-daemon-keep-awake",
			Value: func() protocol.KeepAwakeMode {
				if m := lc.KeepAwake.Get().Mode; m != "" {
					return m
				}
				return app.DaemonConfig.Get().KeepAwakeMode()
			},
			Disabled: unavailable,
			OnChange: app.SetKeepAwakeMode,
			Options: []ui.Option[protocol.KeepAwakeMode]{
				{Value: protocol.KeepAwakeOff, Label: locales.DaemonKeepAwakeOff(cx)},
				{Value: protocol.KeepAwakeOn, Label: locales.DaemonKeepAwakeOn(cx)},
				{Value: protocol.KeepAwakeSession, Label: locales.DaemonKeepAwakeSession(cx)},
			},
		},
	})
}

// quitGuardRow toggles the second quit request asked for while quitting would stop running sessions.
func quitGuardRow(cx *core.Scope, app *state.AppState) core.Node {
	lc := app.Lifecycle
	return settingItem(cx, app, "daemon.quit-guard", motion.FormRow{
		TitleFunc:  func() string { return locales.DaemonQuitGuard(cx) },
		DetailFunc: func() string { return locales.DaemonQuitGuardDetail(cx) },
		Control: motion.Switch{
			TestID:   "settings-daemon-quit-guard",
			Checked:  lc.QuitGuard.Get,
			OnChange: func(on bool) { _ = lc.QuitGuard.Set(on) },
		},
	})
}
