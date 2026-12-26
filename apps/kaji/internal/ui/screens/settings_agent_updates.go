package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentUpdates is the row above the agents that updates all outdated ones, shown while there are any. Mounting it looks for newer releases.
func agentUpdates(cx *core.Scope, app *state.AppState) core.Node {
	working := core.NewSignal(cx, "")
	outdated := func() []protocol.ProviderSnapshotEntry { return protocol.OutdatedProviders(app.Providers.Get()) }
	names := func() string {
		var out []string
		for _, p := range outdated() {
			out = append(out, p.Label)
		}
		return strings.Join(out, ", ")
	}
	cx.Effect(func() {
		if app.ConnStatus.Get() == "connected" {
			cx.Untrack(app.CheckProviderUpdates)
		}
	})
	return core.Show{
		When: func() bool { return working.Get() != "" || len(outdated()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TestID: "agent-updates",
				TitleFunc: func() string {
					if w := working.Get(); w != "" {
						return locales.AgentUpdateRunning(cx, w)
					}
					return locales.AgentUpdatesAvailable(cx, len(outdated()))
				},
				DetailFunc: names,
				Control: motion.Action{
					TestID:   "agent-updates-run",
					TextFunc: func() string { return locales.AgentUpdateAll(cx) },
					Variant:  ui.ButtonPrimary,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return working.Get() != "" },
					OnPress: func() {
						app.UpdateAllProviders(working.Set, func(res state.ProviderUpdates) {
							working.Set("")
							if len(res.Updated) > 0 {
								app.NotifyInfo(locales.AgentUpdatesDone(cx, strings.Join(res.Updated, ", ")))
							}
							if len(res.Busy) > 0 {
								app.NotifyInfo(locales.AgentUpdatesBusy(cx, strings.Join(res.Busy, ", ")))
							}
							if len(res.Failed) > 0 {
								app.NotifyError(strings.Join(res.Failed, "\n"))
							}
						})
					},
				},
			}
		},
	}
}
