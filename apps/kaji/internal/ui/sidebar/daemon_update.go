package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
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
			failed := func() bool { return UpdateFailed(app) }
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
								ContentFunc: func() string { return UpdateTitle(cx, app) },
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
						ContentFunc: func() string { return UpdateDetail(cx, app) },
						Style:       core.Style{FontSize: 11.5, Padding: core.Edges{Left: 21, Right: 6}},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					core.Show{
						When: func() bool { return UpdateCanRestart(app) },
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
										OnPress:  func() { dismiss(); RestartForUpdate(app) },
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

// DaemonUpdateConfirm asks before Restart now stops the work the daemon runs, naming it.
func DaemonUpdateConfirm(cx *core.Scope, app *state.AppState) core.Node {
	u := app.Lifecycle.Updates
	return motion.AlertDialog{
		TestID:    "daemon-update-confirm",
		Open:      u.ConfirmOpen.Get,
		TitleFunc: func() string { return locales.DaemonUpdateConfirmTitle(cx) },
		DescriptionFunc: func() string {
			return locales.DaemonUpdateConfirmStops(cx) + "\n" + shellkit.DaemonBusyWorkList(cx, app)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				u.ConfirmOpen.Set(false)
			}
		},
		Actions: []ui.AlertAction{
			{
				TestID:   "daemon-update-confirm-cancel",
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { u.ConfirmOpen.Set(false) },
			},
			{
				TestID:   "daemon-update-confirm-restart",
				TextFunc: func() string { return locales.DaemonUpdateRestartNow(cx) },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress:  app.RestartDaemonForUpdate,
			},
		},
	}
}

func UpdateTitle(cx *core.Scope, app *state.AppState) string {
	up := app.Lifecycle.Updates.Current.Get()
	switch up.Phase {
	case state.UpdateFailed:
		return locales.DaemonUpdateFailed(cx, up.To)
	case state.UpdateRolledBack:
		return locales.DaemonUpdateRolledBack(cx, up.From)
	}
	return locales.DaemonUpdateReady(cx, up.From, up.To)
}

// UpdateDetail is what the pending update waits for, or how a failed one ended.
func UpdateDetail(cx *core.Scope, app *state.AppState) string {
	up := app.Lifecycle.Updates.Current.Get()
	switch up.Phase {
	case state.UpdatePreparing:
		return locales.DaemonUpdatePreparing(cx)
	case state.UpdateReplacing:
		return locales.DaemonUpdateReplacing(cx)
	case state.UpdateFailed, state.UpdateRolledBack:
		if up.LogPath != "" {
			return locales.DaemonUpdateLog(cx, shellkit.TildePath(up.LogPath))
		}
		return locales.DaemonUpdateFailedEarlier(cx)
	}
	if _, ok := protocol.SupportedProtocols().Common(app.ServerInfo.Get().Protocols()); !ok {
		return locales.DaemonUpdateIncompatible(cx)
	}
	if work := shellkit.DaemonBusySummary(cx, app); work != "" {
		return locales.DaemonUpdateWaiting(cx, work)
	}
	if !up.RetryAt.IsZero() {
		return locales.DaemonUpdateCapped(cx, up.RetryAt.Local().Format("15:04"))
	}
	return locales.DaemonUpdateIdle(cx)
}

func UpdateFailed(app *state.AppState) bool {
	p := app.Lifecycle.Updates.Current.Get().Phase
	return p == state.UpdateFailed || p == state.UpdateRolledBack
}

func UpdateCanRestart(app *state.AppState) bool {
	p := app.Lifecycle.Updates.Current.Get().Phase
	return p == state.UpdateWaiting || p == state.UpdateFailed
}

// RestartForUpdate restarts the daemon into its update, asking first while it runs work.
func RestartForUpdate(app *state.AppState) {
	if app.LocalDaemonBusy() {
		app.Lifecycle.Updates.ConfirmOpen.Set(true)
		return
	}
	app.RestartDaemonForUpdate()
}
