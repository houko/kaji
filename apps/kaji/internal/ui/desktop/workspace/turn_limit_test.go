//go:build !js

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSwarmLimitSaysWhyWorkersStopped shows the limit of a swarm as the lead's conversation does and as the card of a worker it stopped, which offers to go on once but no limit to raise.
func TestSwarmLimitSaysWhyWorkersStopped(t *testing.T) {
	cost := protocol.TurnLimit{StopID: "lim-1", Kind: protocol.LimitSwarmCost, Measure: protocol.LimitMeasureUSD, Limit: 10, Used: 10.4}
	time := protocol.TurnLimit{StopID: "lim-2", Kind: protocol.LimitSwarmTime, Measure: protocol.LimitMeasureMinutes, Limit: 120, Used: 120}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", Limits: &protocol.SessionLimits{Stop: &time}}})
		return core.View{Style: core.Style{Gap: 12, Padding: core.All(12)}, Children: []core.Node{
			workspace.TurnLimitRow(cx, func() protocol.TimelineRow {
				return protocol.TimelineRow{Item: protocol.TimelineItem{Type: protocol.TimelineError, Limit: &cost}}
			}),
			turnLimitCard(cx, s, "se-1"),
		}}
	}, nsgotest.Size(700, 300), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	if got := app.Find("id:turn-limit-stop-title").Text; got != "Swarm cost limit reached: $10.40 of $10.00" {
		t.Errorf("the lead's row says %q", got)
	}
	if got := app.Find("id:turn-limit-title").Text; got != "Swarm time limit reached (120 min)" {
		t.Errorf("the worker's card says %q", got)
	}
	app.Find("id:turn-limit-continue")
	if app.Exists("id:turn-limit-raise") {
		t.Error("the card offers to raise a limit that is not the session's")
	}
	app.Screenshot("turn-limits/06-swarm-stop")
}
