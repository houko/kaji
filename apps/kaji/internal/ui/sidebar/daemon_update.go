package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
