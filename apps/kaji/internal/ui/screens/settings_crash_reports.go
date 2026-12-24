package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/errtrack"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// crashReportsSection is the switch that lets the desktop app send crash reports, off until the user turns it on. errtrack.EnvVar holds it off.
func crashReportsSection(cx *core.Scope, app *state.AppState) core.Node {
	if !errtrack.Supported {
		return core.Group{}
	}
	setting := errtrack.NewSetting(cx)
	return motion.FormSection{
		TitleFunc: func() string { return locales.SettingsPrivacy(cx) },
		Children: []core.Node{
			settingItem(cx, app, "general.crash-reports", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsCrashReports(cx) },
				DetailFunc: func() string { return locales.SettingsCrashReportsDetail(cx) },
				Disabled:   errtrack.ForcedOff,
				Control: motion.Switch{
					TestID:   "settings-crash-reports-switch",
					Checked:  setting.On,
					Disabled: errtrack.ForcedOff,
					OnChange: func(v bool) {
						if err := setting.Set(v); err != nil {
							app.NotifyError(err.Error())
						}
					},
				},
			}),
		},
	}
}
