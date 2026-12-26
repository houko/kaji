package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// daemonUpdateNotice shows the local daemon's pending update among the sidebar's notices (Alma's idle-gated update): what it waits for, a Restart now that asks first while work runs, and how a failed update ended. It shows only while the local host is active: the busy report and the sessions it names are the active host's, and Restart now acts on the local daemon.
func daemonUpdateNotice(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	u := app.Lifecycle.Updates
	dismiss := func() {
		if onDismiss != nil {
			onDismiss()
		}
	}
	return core.Show{
		When: func() bool { return u.Current.Get().Phase != "" && app.ActiveHostID.Get() == "local" },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			failed := func() bool { return sidebar.UpdateFailed(app) }
			tone := func() core.Color {
				if failed() {
					return theme.StatusDanger(cx.Dark())
				}
				return theme.DotRunning(cx.Dark())
			}
			return core.View{
				TestID: "daemon-update-notice",
				Style: core.Style{
					Margin:       core.Symmetric(6, 8),
					Padding:      core.Edges{Top: 8, Bottom: 8, Left: 10, Right: 4},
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
							core.Show{
								When: failed,
								Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.TriangleAlert, 14, tone) },
								Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.RefreshCw, 14, tone) },
							},
							core.Text{
								TestID:      "daemon-update-title",
								ContentFunc: func() string { return sidebar.UpdateTitle(cx, app) },
								Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
							core.Show{
								When: failed,
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    "daemon-update-dismiss",
										Icon:      lucide.X,
										LabelFunc: func() string { return locales.DaemonUpdateDismiss(cx) },
										OnPress: func() {
											app.DismissDaemonUpdate()
											dismiss()
										},
									}
								},
							},
						},
					},
					core.Text{
						TestID:      "daemon-update-detail",
						ContentFunc: func() string { return sidebar.UpdateDetail(cx, app) },
						Style:       core.Style{FontSize: 11.5, Padding: core.Edges{Left: 21, Right: 6}},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					core.Show{
						When: func() bool { return sidebar.UpdateCanRestart(app) },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: 15, Top: 2}},
								Children: []core.Node{
									motion.Action{
										TestID:   "daemon-update-restart-now",
										TextFunc: func() string { return locales.DaemonUpdateRestartNow(cx) },
										Icon:     lucide.RotateCw,
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { dismiss(); sidebar.RestartForUpdate(app) },
									},
								},
							}
						},
					},
				},
			}
		},
	}
}
