package workspace

import (
	"fmt"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnLimitRow renders a row carrying a turn limit: the warning of a turn nearing its time or cost limit, or the record of a limit that stopped the turn or holds the session, whose actions the attention slot offers while it is the session's current stop (turnLimitCard).
func TurnLimitRow(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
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
		Children: TurnLimitSummary(cx, lim, "turn-limit-stop-title"),
	}
}

// TurnLimitText is a limit row's message in the app's language.
func TurnLimitText(cx *core.Scope, lim protocol.TurnLimit) string {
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

// TurnLimitIcon is the icon of a limit's kind.
func TurnLimitIcon(lim protocol.TurnLimit) func() *core.SVG {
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
			theme.Icon(TurnLimitIcon(lim), 13, warning),
			theme.Textf(func() string { return TurnLimitText(cx, lim) }, 11.5, ui.Regular, warning),
		},
	}
}

// TurnLimitSummary is what a stop says: the limit reached and, for a limit that holds the session's next turn, what that means.
func TurnLimitSummary(cx *core.Scope, lim protocol.TurnLimit, titleID string) []core.Node {
	colors := ui.ColorsOf(cx)
	out := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				theme.Icon(TurnLimitIcon(lim), 15, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
				core.Text{
					TestID:      titleID,
					ContentFunc: func() string { return TurnLimitText(cx, lim) },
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

// LimitUnit names the unit of a limit's measure next to its input.
func LimitUnit(cx *core.Scope, lim protocol.TurnLimit) string {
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

// SuggestedLimit is the value the raise editor starts from: twice the limit that was reached, or the limit's worth above what is already used when the last turn overshot it further.
func SuggestedLimit(lim protocol.TurnLimit) float64 {
	v := math.Max(math.Max(lim.Limit*2, lim.Used+lim.Limit), 1)
	if lim.Measure == protocol.LimitMeasureMinutes {
		v = math.Min(v, protocol.MaxTurnMaxMinutes)
	}
	return v
}

// RaiseLimitRequest sets the limit that made the stop lim to v on the session, naming the stop so the daemon continues the stopped work.
func RaiseLimitRequest(ag protocol.SessionSnapshot, lim protocol.TurnLimit, v float64) protocol.SessionLimitsSetRequest {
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
