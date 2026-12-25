package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// daemonLogsDialog shows the tail of the active daemon's daemon.log, as Paseo's Settings > Daemon logs viewer does.
func daemonLogsDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	lc := app.Lifecycle
	return motion.Dialog{
		TestID:    "daemon-logs-dialog",
		Open:      lc.LogsOpen.Get,
		TitleFunc: func() string { return locales.DaemonLogsTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(760), core.Pt(900)),
		OnOpenChange: func(open bool, _ base.Reason) {
			lc.LogsOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100)},
				Children: []core.Node{
					theme.Textf(lc.LogPath.Get, 11, ui.Regular, colors.Muted),
					core.Scroll{
						Style: core.Style{Height: core.Pt(360), CornerRadius: 8, Borders: core.All(1), Padding: core.All(8)},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.AllColors(colors.Line()), Background: colors.Inset()}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(lc.LogLines.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return locales.DaemonLogsEmpty(cx) }, 12, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "daemon-logs-text",
										ContentFunc: func() string { return strings.Join(lc.LogLines.Get(), "\n") },
										Selectable:  core.SelectableOn,
										StyleFunc: func() core.Style {
											return core.Style{FontFamily: ui.Mono, FontSize: 11, Color: colors.Text()}
										},
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "daemon-logs-refresh",
										TextFunc: func() string { return locales.DaemonLogsRefresh(cx) },
										Icon:     lucide.RefreshCw,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress:  app.LoadDaemonLogs,
									},
									motion.Action{
										TestID:   "daemon-logs-copy",
										TextFunc: func() string { return locales.DaemonLogsCopy(cx) },
										Icon:     lucide.Copy,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return len(lc.LogLines.Get()) == 0 },
										OnPress: func() {
											cx.SetClipboard(strings.Join(lc.LogLines.GetUntracked(), "\n"))
											app.NotifyInfo(locales.DaemonLogsCopied(cx))
										},
									},
								},
							},
							motion.Action{
								TestID:   "daemon-logs-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { lc.LogsOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// copyDaemonDiagnostics copies the daemon's redacted diagnostics.request report (process, config, sessions, providers, tools, log tail).
func copyDaemonDiagnostics(cx *core.Scope, app *state.AppState) {
	go func() {
		report, err := app.FetchDaemonDiagnostics()
		app.Scope.Post(func() {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			cx.SetClipboard(report)
			app.NotifyInfo(locales.DiagnosticsDaemonCopied(cx))
		})
	}()
}
