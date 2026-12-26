package screens

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func StrategyAction(cx *core.Scope, action string) string {
	switch action {
	case "complete":
		return locales.StudioGoalMet(cx)
	case "propose":
		return locales.StudioNewRound(cx)
	default:
		return locales.StudioGoalHold(cx)
	}
}

func studioStrategy(cx *core.Scope, game *state.StudioState, it protocol.BotItem, look companydata.MissionLook, budget func(string) float64, back func(), open func(protocol.BotItem)) core.Node {
	m := it.Studio
	goal, next := m.Mandate, m.Strategy
	colors := ui.ColorsOf(cx)
	var nodes []core.Node
	if back != nil {
		nodes = append(nodes, motion.Action{TestID: "studio-strategy-back", Icon: lucide.ArrowLeft, Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.BrowserBack(cx) }, OnPress: back})
	}
	nodes = append(nodes,
		look.Say(func() string {
			return fmt.Sprintf("%s %d   /   %s", locales.StudioRound(cx), goal.Round, locales.StudioObjective(cx))
		}, 13, ui.Semibold, colors.Accent),
		look.Prose(core.Text{Content: goal.Objective, Style: core.Style{FontSize: 18, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)}),
		look.Say(func() string {
			return fmt.Sprintf("%s   $%.4f    ·    %s %d", locales.StudioCumulative(cx), goal.SettledUSD+m.PriorUSD+m.SpentUSD(), locales.StudioTurnsUsed(cx), goal.SettledTurns+m.TurnsUsed())
		}, 13, ui.Medium, colors.Muted),
		look.Say(func() string { return locales.StudioStrategy(cx) + "  ·  " + StrategyAction(cx, next.Action) }, 15, ui.Semibold, colors.Accent),
		look.Prose(core.Text{Content: next.Reason, StyleFunc: theme.Colored(colors.Text)}),
	)
	if next.Action == "propose" {
		nodes = append(nodes, look.Quote(
			look.Prose(core.Text{Content: next.Brief, Style: core.Style{FontSize: 16, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)}),
			look.Say(func() string { return locales.StudioCriteria(cx) }, 13, ui.Medium, colors.Muted),
			look.Prose(core.Text{Content: next.Criteria, StyleFunc: theme.Colored(colors.Text)}),
		))
		if m.NextCycle != "" {
			nodes = append(nodes, look.Say(func() string { return locales.StudioRoundStarted(cx) }, 14, ui.Semibold, colors.Accent))
		} else if !m.OwnerReview && it.Status == protocol.BotItemNeedsYou && m.Phase == "review" {
			value := core.NewSignal(cx, "")
			turnsText := core.NewSignal(cx, "")
			// -1 marks invalid input; blank means no ceiling.
			turns := func() int {
				raw := strings.TrimSpace(turnsText.Get())
				if raw == "" {
					return 0
				}
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > protocol.MaxStudioTurns {
					return -1
				}
				return n
			}
			if m.Provider != "demo" {
				nodes = append(nodes, look.Field(motion.Input{TestID: "studio-next-budget", Value: value.Get, OnChange: value.Set, LabelFunc: func() string { return locales.StudioNextBudget(cx) }, PlaceholderFunc: func() string { return locales.StudioNextBudget(cx) }}),
					look.Field(motion.Input{TestID: "studio-next-turns", Value: turnsText.Get, OnChange: turnsText.Set, LabelFunc: func() string { return locales.StudioTurnCeiling(cx) }, PlaceholderFunc: func() string { return locales.StudioTurnCeilingHint(cx) }}))
			}
			nodes = append(nodes, look.Say(func() string { return locales.StudioNextHint(cx) }, 13, ui.Regular, colors.Muted),
				look.Run(motion.Action{TestID: "studio-fund-next", Icon: lucide.CheckCheck, Busy: game.Busy.Get, TextFunc: func() string { return locales.StudioFundNext(cx) }, Disabled: func() bool {
					v, n := budget(value.Get()), turns()
					return game.Busy.Get() || !protocol.ValidStudioBudget(v) || n < 0 || m.Provider != "demo" && v <= 0 && n <= 0
				}, OnPress: func() { game.FundNext(it, budget(value.Get()), turns(), open) }}))
		}
	}
	return core.View{TestID: "studio-strategy-detail", Style: core.Style{Gap: 12}, Children: nodes}
}
