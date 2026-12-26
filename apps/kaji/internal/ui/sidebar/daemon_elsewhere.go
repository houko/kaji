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

// daemonElsewhereNotice says among the sidebar's notices that the app shows another daemon than this computer's, whose sessions are therefore missing here, and switches to it.
func daemonElsewhereNotice(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	lc := app.Lifecycle
	return core.Show{
		When: func() bool { return elsewhereShown(app) },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			tone := func() core.Color { return theme.StatusWarning(cx.Dark()) }
			return core.View{
				TestID: "daemon-elsewhere-notice",
				Style: core.Style{
					Margin:       core.Symmetric(6, 8),
					Padding:      core.Symmetric(8, 10),
					CornerRadius: 10,
					BorderWidth:  1,
					Gap:          4,
					FlexShrink:   core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: ui.Alpha(tone(), 0.10), BorderColor: ui.Alpha(tone(), 0.35)}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7},
						Children: []core.Node{
							theme.Icon(lucide.TriangleAlert, 14, tone),
							core.Text{
								ContentFunc: func() string { return locales.DaemonElsewhereTitle(cx) },
								Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
								StyleFunc:   theme.Colored(colors.Text),
							},
						},
					},
					core.Text{
						ContentFunc: func() string {
							return locales.DaemonElsewhereDetail(cx, state.ShownHome(lc.Elsewhere.Get()), state.ShownHome(lc.Home.Get()))
						},
						Style:     core.Style{FontSize: 11.5, Padding: core.Edges{Left: 21}},
						StyleFunc: theme.Colored(colors.Muted),
					},
					core.View{
						Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: 15, Top: 2}},
						Children: []core.Node{
							motion.Action{
								TestID:   "daemon-elsewhere-switch",
								TextFunc: func() string { return locales.DaemonElsewhereSwitch(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return lc.Busy.Get() != "" },
								OnPress:  func() { onDismiss(); app.FollowHostDaemon(true) },
							},
						},
					},
				},
			}
		},
	}
}
