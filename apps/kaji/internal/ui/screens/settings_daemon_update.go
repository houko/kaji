package screens

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// updateRestartCaps are the daily caps offered for update restarts (update_restart_window.max_per_day).
var updateRestartCaps = []int{1, 2, 3, 4, 6}

// daemonUpdateRows shows what holds an update restart of the active host's daemon (running turns, schedule runs, workflow runs and session moves) and how many update restarts a day may take.
func daemonUpdateRows(cx *core.Scope, app *state.AppState) []core.Node {
	connected := func() bool { return app.ConnStatus.Get() == "connected" }
	options := make([]ui.Option[int], 0, len(updateRestartCaps))
	for _, n := range updateRestartCaps {
		options = append(options, ui.Option[int]{Value: n, Label: strconv.Itoa(n)})
	}
	return []core.Node{
		settingItem(cx, app, "daemon.running-work", motion.FormRow{
			TitleFunc:  func() string { return locales.DaemonRunningWork(cx) },
			DetailFunc: func() string { return locales.DaemonRunningWorkDetail(cx) },
			TestID:     "settings-daemon-running-work",
			Value: func() string {
				if !connected() {
					return "—"
				}
				if work := shellkit.DaemonBusySummary(cx, app); work != "" {
					return work
				}
				return locales.DaemonBusyIdle(cx)
			},
		}),
		settingItem(cx, app, "daemon.update-restarts", motion.FormRow{
			TitleFunc:  func() string { return locales.DaemonUpdateRestartsPerDay(cx) },
			DetailFunc: func() string { return locales.DaemonUpdateRestartsPerDayDetail(cx) },
			TestID:     "settings-daemon-update-restarts-row",
			Control: motion.Select[int]{
				TestID:   "settings-daemon-update-restarts",
				Value:    func() int { return app.DaemonConfig.Get().UpdateRestartWindow.EffectiveMaxPerDay() },
				Disabled: func() bool { return !connected() },
				OnChange: app.SetUpdateRestartsPerDay,
				Options:  options,
			},
		}),
	}
}
