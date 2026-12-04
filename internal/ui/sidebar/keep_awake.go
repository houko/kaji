package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
)

// keepAwakeIndicator is the sidebar's notice that the active host's daemon holds its computer awake (Orca's caffeinate status segment); it opens the setting, calling done first. The last status of a host that disconnected (a stopped local daemon, say) no longer holds, so it shows only while connected.
func keepAwakeIndicator(cx *core.Scope, app *state.AppState, done func()) core.Node {
	return core.Show{
		When: func() bool { return keepAwakeShown(app) },
		Then: func(cx *core.Scope) core.Node {
			return ui.Button{
				TestID:   "sidebar-keep-awake",
				TextFunc: func() string { return locales.DaemonKeepAwakeActive(cx) },
				Icon:     lucide.Coffee,
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				Tint:     func() core.Color { return theme.DotWarning(cx.Dark()) },
				Style:    core.Style{Width: core.Pct(100), JustifyContent: core.JustifyStart},
				OnPress: func() {
					done()
					app.SettingsSection.Set("general")
					app.ActiveNav.Set(state.NavSettings)
				},
			}
		},
	}
}
