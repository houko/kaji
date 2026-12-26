package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// keepAwakeIndicator is the sidebar's notice that the active host's daemon holds its computer awake (Orca's caffeinate status segment); it opens the setting, calling done first. The last status of a host that disconnected (a stopped local daemon, say) no longer holds, so it shows only while connected.
func keepAwakeIndicator(cx *core.Scope, app *state.AppState, done func()) core.Node {
	return core.Show{
		When: func() bool { return keepAwakeShown(app) },
		Then: func(cx *core.Scope) core.Node {
			return motion.Action{
				TestID: "sidebar-keep-awake",
				TextFunc: func() string {
					if app.Lifecycle.KeepAwake.Get().Partial {
						return locales.DaemonKeepAwakePartialNotice(cx)
					}
					return locales.DaemonKeepAwakeActive(cx)
				},
				Icon:    lucide.Coffee,
				Variant: ui.ButtonGhost,
				Size:    ui.SizeSmall,
				Tint:    func() core.Color { return theme.DotWarning(cx.Dark()) },
				Style:   core.Style{Width: core.Pct(100), JustifyContent: core.JustifyStart},
				OnPress: func() {
					done()
					app.OpenSetting("daemon.keep-awake")
				},
			}
		},
	}
}
