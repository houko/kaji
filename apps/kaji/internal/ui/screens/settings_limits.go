package screens

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Preset choices of the limits editor; 0 turns a limit off. A value set elsewhere (config.yaml, the CLI) joins the list.
var (
	limitMinuteChoices      = []int{0, 15, 30, 60, 120, 240}
	limitTurnCostChoices    = []float64{0, 1, 2, 5, 10, 20}
	limitSessionCostChoices = []float64{0, 5, 10, 20, 50, 100}
	limitBudgetTurnChoices  = []int{0, 5, 10, 20, 50, 100}
	limitBudgetTokenChoices = []int{0, 100_000, 500_000, 1_000_000, 5_000_000}
	limitBudgetCostChoices  = []float64{0, 1, 2, 5, 10, 20}
)

// settingsLimits edits the daemon's guard rails for unattended sessions (Alma's run limits): the wall-time and cost limit of every turn, the lifetime cost cap of every session, and the budget sessions give the sessions they create. Sessions can override them with `kaji session limits`.
func settingsLimits(cx *core.Scope, app *state.AppState) core.Node {
	cfg := func() protocol.DaemonConfig { return app.DaemonConfig.Get() }
	set := app.SetLimitSettings
	off := func() string { return locales.SettingsLimitsOff(cx) }
	usd := func(v float64) string {
		if v == 0 {
			return off()
		}
		return fmt.Sprintf("$%g", v)
	}
	return motion.FormSection{
		TestID:     "settings-limits",
		TitleFunc:  func() string { return locales.SettingsLimitsTitle(cx) },
		FooterFunc: func() string { return locales.SettingsLimitsFooter(cx) },
		Children: []core.Node{
			settingItem(cx, app, "limits.turn-time", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsTurnTime(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsTurnTimeDetail(cx) },
				Control: motion.Select[int]{
					TestID:    "settings-limits-turn-minutes",
					LabelFunc: func() string { return locales.SettingsLimitsTurnTime(cx) },
					Value:     func() int { return cfg().TurnMaxMinutes },
					OptionsFunc: func() []ui.Option[int] {
						return limitOptions(limitMinuteChoices, cfg().TurnMaxMinutes, func(v int) string {
							if v == 0 {
								return off()
							}
							return locales.SettingsLimitsMinutes(cx, v)
						})
					},
					OnChange: func(v int) { set(func(c *protocol.DaemonConfig) { c.TurnMaxMinutes = v }) },
				},
			}),
			settingItem(cx, app, "limits.turn-cost", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsTurnCost(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsCostDetail(cx) },
				Control: motion.Select[float64]{
					TestID:      "settings-limits-turn-cost",
					LabelFunc:   func() string { return locales.SettingsLimitsTurnCost(cx) },
					Value:       func() float64 { return cfg().TurnMaxCostUSD },
					OptionsFunc: func() []ui.Option[float64] { return limitOptions(limitTurnCostChoices, cfg().TurnMaxCostUSD, usd) },
					OnChange:    func(v float64) { set(func(c *protocol.DaemonConfig) { c.TurnMaxCostUSD = v }) },
				},
			}),
			settingItem(cx, app, "limits.session-cost", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsSessionCost(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsSessionCostDetail(cx) },
				Control: motion.Select[float64]{
					TestID:    "settings-limits-session-cost",
					LabelFunc: func() string { return locales.SettingsLimitsSessionCost(cx) },
					Value:     func() float64 { return cfg().SessionMaxCostUSD },
					OptionsFunc: func() []ui.Option[float64] {
						return limitOptions(limitSessionCostChoices, cfg().SessionMaxCostUSD, usd)
					},
					OnChange: func(v float64) { set(func(c *protocol.DaemonConfig) { c.SessionMaxCostUSD = v }) },
				},
			}),
			settingItem(cx, app, "limits.subagent-turns", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsChildTurns(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsChildDetail(cx) },
				Control: motion.Select[int]{
					TestID:    "settings-limits-child-turns",
					LabelFunc: func() string { return locales.SettingsLimitsChildTurns(cx) },
					Value:     func() int { return cfg().ChildSessionDefaultBudget.Turns },
					OptionsFunc: func() []ui.Option[int] {
						return limitOptions(limitBudgetTurnChoices, cfg().ChildSessionDefaultBudget.Turns, func(v int) string {
							if v == 0 {
								return off()
							}
							return locales.SettingsLimitsTurns(cx, v)
						})
					},
					OnChange: func(v int) { set(func(c *protocol.DaemonConfig) { c.ChildSessionDefaultBudget.Turns = v }) },
				},
			}),
			settingItem(cx, app, "limits.subagent-tokens", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsLimitsChildTokens(cx) },
				Control: motion.Select[int]{
					TestID:    "settings-limits-child-tokens",
					LabelFunc: func() string { return locales.SettingsLimitsChildTokens(cx) },
					Value:     func() int { return cfg().ChildSessionDefaultBudget.Tokens },
					OptionsFunc: func() []ui.Option[int] {
						return limitOptions(limitBudgetTokenChoices, cfg().ChildSessionDefaultBudget.Tokens, func(v int) string {
							if v == 0 {
								return off()
							}
							return locales.SettingsLimitsTokens(cx, strconv.Itoa(v))
						})
					},
					OnChange: func(v int) { set(func(c *protocol.DaemonConfig) { c.ChildSessionDefaultBudget.Tokens = v }) },
				},
			}),
			settingItem(cx, app, "limits.subagent-cost", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsLimitsChildCost(cx) },
				Control: motion.Select[float64]{
					TestID:    "settings-limits-child-cost",
					LabelFunc: func() string { return locales.SettingsLimitsChildCost(cx) },
					Value:     func() float64 { return cfg().ChildSessionDefaultBudget.CostUSD },
					OptionsFunc: func() []ui.Option[float64] {
						return limitOptions(limitBudgetCostChoices, cfg().ChildSessionDefaultBudget.CostUSD, usd)
					},
					OnChange: func(v float64) { set(func(c *protocol.DaemonConfig) { c.ChildSessionDefaultBudget.CostUSD = v }) },
				},
			}),
		},
	}
}

// limitOptions lists the preset choices, with the current value added in order when it is not one of them.
func limitOptions[T int | float64](choices []T, current T, label func(T) string) []ui.Option[T] {
	if !slices.Contains(choices, current) {
		choices = append(slices.Clone(choices), current)
		slices.Sort(choices)
	}
	out := make([]ui.Option[T], 0, len(choices))
	for _, v := range choices {
		out = append(out, ui.Option[T]{Value: v, Label: label(v)})
	}
	return out
}
