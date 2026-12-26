package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnLimitCard is the attention slot's card of the limit session sessionID is stopped by: the stop and the offers to raise the limit, which lets the stopped work continue, or to continue once past it.
func turnLimitCard(cx *core.Scope, app *state.AppState, sessionID string) core.Node {
	// A stop does not change while the slot shows its card, which the stop's ID keys.
	var lim protocol.TurnLimit
	if ag := core.Untracked(cx, func() *protocol.SessionSnapshot { return app.Session(sessionID) }); ag != nil && ag.Limits != nil && ag.Limits.Stop != nil {
		lim = *ag.Limits.Stop
	}
	current := func() *protocol.SessionSnapshot {
		ag := app.Session(sessionID)
		if ag == nil || ag.Limits == nil || ag.Limits.Stop == nil || ag.Limits.Stop.StopID != lim.StopID {
			return nil
		}
		return ag
	}
	colors := ui.ColorsOf(cx)
	raising := core.NewSignal(cx, false)
	value := core.NewSignal(cx, workspace.SuggestedLimit(lim))
	submit := func() {
		if ag := current(); ag != nil {
			app.SetSessionLimits(workspace.RaiseLimitRequest(*ag, lim, value.Get()))
		}
		raising.Set(false)
	}
	body := append(workspace.TurnLimitSummary(cx, lim, "turn-limit-title"), core.Show{
		When: raising.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap, Margin: core.Edges{Top: 2}},
				Children: []core.Node{
					raiseLimitInput(cx, lim, value),
					theme.Textf(func() string { return workspace.LimitUnit(cx, lim) }, 12, ui.Regular, colors.Muted),
					motion.Action{
						TestID:   "turn-limit-raise-save",
						TextFunc: func() string { return locales.ActionSave(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						Disabled: func() bool { return value.Get() <= lim.Limit },
						OnPress:  submit,
					},
					motion.Action{
						TestID:   "turn-limit-raise-cancel",
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  func() { raising.Set(false) },
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap, Margin: core.Edges{Top: 2}},
				Children: []core.Node{
					core.Show{
						// The limit of a swarm is a setting of the daemon, and raising it brings no stopped swarm back.
						When: func() bool { return !lim.OfSwarm() },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID:   "turn-limit-raise",
								TextFunc: func() string { return locales.TurnLimitRaise(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { value.Set(workspace.SuggestedLimit(lim)); raising.Set(true) },
							}
						},
					},
					motion.Action{
						TestID:   "turn-limit-continue",
						TextFunc: func() string { return locales.TurnLimitContinueOnce(cx) },
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress: func() {
							if ag := current(); ag != nil {
								app.SetSessionLimits(protocol.SessionLimitsSetRequest{SessionID: ag.ID, StopID: lim.StopID, ContinueOnce: true})
							}
						},
					},
				},
			}
		},
	})
	return core.View{TestID: "turn-limit-card", Style: core.Style{Gap: 6}, Children: body}
}

// raiseLimitInput edits the new limit, stepping in units that suit the limit's measure.
func raiseLimitInput(cx *core.Scope, lim protocol.TurnLimit, value *core.Signal[float64]) core.Node {
	in := ui.NumberInput{
		TestID:    "turn-limit-raise-input",
		LabelFunc: func() string { return locales.TurnLimitNewLimit(cx) },
		Value:     value.Get,
		OnChange:  value.Set,
		Min:       0,
		Step:      1,
		Style:     core.Style{Width: core.Pt(130)},
	}
	switch lim.Measure {
	case protocol.LimitMeasureMinutes:
		in.Step = 5
		in.Precision = 1
		in.Max = protocol.MaxTurnMaxMinutes
	case protocol.LimitMeasureUSD:
		in.Precision = 0.01
	case protocol.LimitMeasureTokens:
		in.Step = 10000
		in.Precision = 1
	}
	return in
}
