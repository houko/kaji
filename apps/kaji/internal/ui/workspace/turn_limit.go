package workspace

import (
	"fmt"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnLimitRow renders a row carrying a turn limit: the warning of a turn nearing its time or cost limit, or the record of a limit that stopped the turn or holds the session, whose actions the attention slot offers while it is the session's current stop (turnLimitCard).
func turnLimitRow(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	// Limit rows never change once appended, so the row is decided when it is built.
	lim := *itemFn().Item.Limit
	if lim.StopID == "" {
		return turnLimitNotice(cx, lim)
	}
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "turn-limit-stop-row",
		Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Raised(), BorderColor: theme.StatusWarning(cx.Dark())}
		},
		Children: turnLimitSummary(cx, lim, "turn-limit-stop-title"),
	}
}

// turnLimitText is a limit row's message in the app's language.
func turnLimitText(cx *core.Scope, lim protocol.TurnLimit) string {
	minutes := func(v float64) string { return strconv.Itoa(int(math.Round(v))) }
	if lim.StopID == "" {
		if lim.Kind == protocol.LimitTurnTime {
			return locales.TurnLimitTimeNotice(cx, minutes(lim.Left()), minutes(lim.Limit))
		}
		return locales.TurnLimitCostNotice(cx, formatUSD(lim.Left()), formatUSD(lim.Limit))
	}
	switch lim.Kind {
	case protocol.LimitTurnTime:
		return locales.TurnLimitTimeStopped(cx, minutes(lim.Limit))
	case protocol.LimitTurnCost:
		return locales.TurnLimitCostStopped(cx, formatUSD(lim.Limit))
	case protocol.LimitCostCap:
		return locales.TurnLimitCostCap(cx, formatUSD(lim.Limit))
	case protocol.LimitSwarmCost:
		return locales.TurnLimitSwarmCost(cx, formatUSD(lim.Used), formatUSD(lim.Limit))
	case protocol.LimitSwarmTime:
		return locales.TurnLimitSwarmTime(cx, minutes(lim.Limit))
	}
	switch lim.Measure {
	case protocol.LimitMeasureTurns:
		return locales.TurnLimitBudgetTurns(cx, int(lim.Limit))
	case protocol.LimitMeasureTokens:
		return locales.TurnLimitBudgetTokens(cx, strconv.Itoa(int(lim.Limit)))
	}
	return locales.TurnLimitBudgetCost(cx, formatUSD(lim.Limit))
}

// formatUSD writes an amount in US dollars with cents.
func formatUSD(v float64) string { return fmt.Sprintf("$%.2f", v) }

// turnLimitIcon is the icon of a limit's kind.
func turnLimitIcon(lim protocol.TurnLimit) func() *core.SVG {
	switch {
	case lim.Kind == protocol.LimitTurnTime, lim.Kind == protocol.LimitSwarmTime:
		return lucide.Timer
	case lim.Kind == protocol.LimitBudget && lim.Measure != protocol.LimitMeasureUSD:
		return lucide.Gauge
	}
	return lucide.CircleDollarSign
}

// turnLimitNotice is the timeline warning of a turn that used most of its time or cost limit.
func turnLimitNotice(cx *core.Scope, lim protocol.TurnLimit) core.Node {
	warning := func() core.Color { return theme.StatusWarning(cx.Dark()) }
	return core.View{
		TestID: "turn-limit-notice",
		Style:  core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(turnLimitIcon(lim), 13, warning),
			theme.Textf(func() string { return turnLimitText(cx, lim) }, 11.5, ui.Regular, warning),
		},
	}
}

// turnLimitSummary is what a stop says: the limit reached and, for a limit that holds the session's next turn, what that means.
func turnLimitSummary(cx *core.Scope, lim protocol.TurnLimit, titleID string) []core.Node {
	colors := ui.ColorsOf(cx)
	out := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				theme.Icon(turnLimitIcon(lim), 15, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
				core.Text{
					TestID:      titleID,
					ContentFunc: func() string { return turnLimitText(cx, lim) },
					Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
				},
			},
		},
	}
	switch {
	case lim.Holds():
		out = append(out, theme.Textf(func() string { return locales.TurnLimitHeldDetail(cx) }, 11.5, ui.Regular, colors.Muted))
	case lim.OfSwarm():
		out = append(out, theme.Textf(func() string { return locales.TurnLimitSwarmDetail(cx) }, 11.5, ui.Regular, colors.Muted))
	}
	return out
}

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
	value := core.NewSignal(cx, suggestedLimit(lim))
	submit := func() {
		if ag := current(); ag != nil {
			app.SetSessionLimits(raiseLimitRequest(*ag, lim, value.Get()))
		}
		raising.Set(false)
	}
	body := append(turnLimitSummary(cx, lim, "turn-limit-title"), core.Show{
		When: raising.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap, Margin: core.Edges{Top: 2}},
				Children: []core.Node{
					raiseLimitInput(cx, lim, value),
					theme.Textf(func() string { return limitUnit(cx, lim) }, 12, ui.Regular, colors.Muted),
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
								OnPress:  func() { value.Set(suggestedLimit(lim)); raising.Set(true) },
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

// limitUnit names the unit of a limit's measure next to its input.
func limitUnit(cx *core.Scope, lim protocol.TurnLimit) string {
	switch lim.Measure {
	case protocol.LimitMeasureMinutes:
		return locales.TurnLimitUnitMinutes(cx)
	case protocol.LimitMeasureTurns:
		return locales.TurnLimitUnitTurns(cx)
	case protocol.LimitMeasureTokens:
		return locales.TurnLimitUnitTokens(cx)
	}
	return "USD"
}

// suggestedLimit is the value the raise editor starts from: twice the limit that was reached, or the limit's worth above what is already used when the last turn overshot it further.
func suggestedLimit(lim protocol.TurnLimit) float64 {
	v := math.Max(math.Max(lim.Limit*2, lim.Used+lim.Limit), 1)
	if lim.Measure == protocol.LimitMeasureMinutes {
		v = math.Min(v, protocol.MaxTurnMaxMinutes)
	}
	return v
}

// raiseLimitRequest sets the limit that made the stop lim to v on the session, naming the stop so the daemon continues the stopped work.
func raiseLimitRequest(ag protocol.SessionSnapshot, lim protocol.TurnLimit, v float64) protocol.SessionLimitsSetRequest {
	req := protocol.SessionLimitsSetRequest{SessionID: ag.ID, StopID: lim.StopID}
	switch lim.Kind {
	case protocol.LimitTurnTime:
		n := int(math.Round(v))
		req.TurnMaxMinutes = &n
	case protocol.LimitTurnCost:
		req.TurnMaxCostUSD = &v
	case protocol.LimitCostCap:
		req.MaxCostUSD = &v
	case protocol.LimitBudget:
		b := protocol.ChildBudget{}
		if ag.Limits != nil && ag.Limits.Budget != nil {
			b = *ag.Limits.Budget
		}
		switch lim.Measure {
		case protocol.LimitMeasureTurns:
			b.Turns = int(math.Round(v))
		case protocol.LimitMeasureTokens:
			b.Tokens = int(math.Round(v))
		default:
			b.CostUSD = v
		}
		req.Budget = &b
	}
	return req
}
