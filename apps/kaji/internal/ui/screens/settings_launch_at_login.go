package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// StartsAtLogin reports whether this is an app a computer can start at login (tracked): neither a phone's nor a page in a browser.
func StartsAtLogin(cx *core.Scope) bool {
	return cx.Env().Desktop() && cx.Env().OS() != core.OSWeb
}

// launchAtLoginRows has the system start Kaji as the user logs in, and says whether it then opens its window. The first switch shows what the system answers, asked again whenever the user comes back to the app, since the system's own settings hold the same switch and may keep an app off that asks. The app remembers nothing of it itself.
func launchAtLoginRows(cx *core.Scope, app *state.AppState) []core.Node {
	if !StartsAtLogin(cx) {
		return nil
	}
	on := core.NewSignal(cx, false)
	refused := core.NewSignal(cx, false)
	cx.Effect(func() {
		if cx.Env().Lifecycle() != core.LifecycleActive {
			return
		}
		desktop.LaunchAtLogin(cx, func(v bool) {
			on.Set(v)
			if v {
				refused.Set(false)
			}
		})
	})
	return []core.Node{settingItem(cx, app, "general.launch-at-login", motion.FormRow{
		TitleFunc: func() string { return locales.SettingsLaunchAtLogin(cx) },
		DetailFunc: func() string {
			if refused.Get() {
				return locales.SettingsLaunchAtLoginRefused(cx)
			}
			return ""
		},
		Control: motion.Switch{
			TestID:  "settings-launch-at-login",
			Checked: on.Get,
			OnChange: func(v bool) {
				// Shown at once and taken back when the system answers otherwise.
				on.Set(v)
				desktop.SetLaunchAtLogin(cx, v)
				desktop.LaunchAtLogin(cx, func(got bool) {
					on.Set(got)
					refused.Set(v && !got)
				})
			},
		},
	}), settingItem(cx, app, "general.start-hidden", motion.FormRow{
		TitleFunc: func() string { return locales.SettingsStartHidden(cx) },
		Control: motion.Switch{
			TestID:   "settings-start-hidden",
			Checked:  app.StartHidden.Get,
			Disabled: func() bool { return !on.Get() },
			OnChange: func(v bool) { _ = app.StartHidden.Set(v) },
		},
	})}
}
