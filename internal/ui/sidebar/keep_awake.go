package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
)

// keepAwakeIndicator shows a coffee cup in the host footer while the active host's daemon holds its computer awake (Orca's caffeinate status segment); it opens the setting. The last status of a host that disconnected (a stopped local daemon, say) no longer holds, so it shows only while connected.
func keepAwakeIndicator(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{
		When: func() bool { return app.ConnStatus.Get() == "connected" && app.Lifecycle.KeepAwake.Get().Active },
		Then: func(cx *core.Scope) core.Node {
			return ui.IconButton{
				TestID:    "sidebar-keep-awake",
				Icon:      lucide.Coffee,
				LabelFunc: func() string { return locales.DaemonKeepAwakeActive(cx) },
				Tint:      func() core.Color { return theme.DotWarning(cx.Dark()) },
				OnPress: func() {
					app.SettingsSection.Set("general")
					app.ActiveNav.Set(state.NavSettings)
				},
			}
		},
	}
}
