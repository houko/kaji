package screens

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Preset choices of the limits editor; 0 turns a limit off, except those of swarms, which always have one. A value set elsewhere (config.yaml, the CLI) joins the list.
var (
	limitMinuteChoices      = []int{0, 15, 30, 60, 120, 240}
	limitTurnCostChoices    = []float64{0, 1, 2, 5, 10, 20}
	limitSessionCostChoices = []float64{0, 5, 10, 20, 50, 100}
	limitBudgetTurnChoices  = []int{0, 5, 10, 20, 50, 100}
	limitBudgetTokenChoices = []int{0, 100_000, 500_000, 1_000_000, 5_000_000}
	limitBudgetCostChoices  = []float64{0, 1, 2, 5, 10, 20}
	limitSwarmTaskChoices   = []int{8, 16, protocol.DefaultSwarmMaxTasks, 64, 100, protocol.MaxSwarmTasks}
	limitSwarmWorkerChoices = []int{2, 4, protocol.DefaultSwarmMaxWorkers, 16, 32, protocol.MaxSwarmWorkers}
	limitSwarmCostChoices   = []float64{2, 5, protocol.DefaultSwarmMaxCostUSD, 20, 50, 100, protocol.MaxSwarmMaxCostUSD}
	limitSwarmMinuteChoices = []int{15, 30, 60, protocol.DefaultSwarmMaxMinutes, 240, 480, protocol.MaxSwarmMaxMinutes}
)

// settingsLimits edits the daemon's guard rails for unattended sessions (Alma's run limits): the wall-time and cost limit of every turn, the lifetime cost cap of every session, the budget sessions give the sessions they create, and the size and budget of swarms. Sessions can override all but those of swarms with `kaji session limits`.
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
							return locales.SettingsLimitsTokens(cx, usageview.CompactTokens(int64(v)))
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
			settingItem(cx, app, "limits.swarm-tasks", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsSwarmTasks(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsSwarmTasksDetail(cx) },
				Control: motion.Select[int]{
					TestID:    "settings-limits-swarm-tasks",
					LabelFunc: func() string { return locales.SettingsLimitsSwarmTasks(cx) },
					Value:     func() int { return cfg().SwarmTaskCap() },
					OptionsFunc: func() []ui.Option[int] {
						return limitOptions(limitSwarmTaskChoices, cfg().SwarmTaskCap(), func(v int) string { return locales.SettingsLimitsSwarmTaskCount(cx, v) })
					},
					OnChange: func(v int) { set(func(c *protocol.DaemonConfig) { c.SwarmMaxTasks = v }) },
				},
			}),
			settingItem(cx, app, "limits.swarm-workers", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsSwarmWorkers(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsSwarmWorkersDetail(cx) },
				Control: motion.Select[int]{
					TestID:    "settings-limits-swarm-workers",
					LabelFunc: func() string { return locales.SettingsLimitsSwarmWorkers(cx) },
					Value:     func() int { return cfg().SwarmWorkerCap() },
					OptionsFunc: func() []ui.Option[int] {
						return limitOptions(limitSwarmWorkerChoices, cfg().SwarmWorkerCap(), func(v int) string { return locales.SettingsLimitsSwarmWorkerCount(cx, v) })
					},
					OnChange: func(v int) { set(func(c *protocol.DaemonConfig) { c.SwarmMaxWorkers = v }) },
				},
			}),
			settingItem(cx, app, "limits.swarm-cost", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsSwarmCost(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsSwarmCostDetail(cx) },
				Control: motion.Select[float64]{
					TestID:      "settings-limits-swarm-cost",
					LabelFunc:   func() string { return locales.SettingsLimitsSwarmCost(cx) },
					Value:       func() float64 { return cfg().SwarmCostCap() },
					OptionsFunc: func() []ui.Option[float64] { return limitOptions(limitSwarmCostChoices, cfg().SwarmCostCap(), usd) },
					OnChange:    func(v float64) { set(func(c *protocol.DaemonConfig) { c.SwarmMaxCostUSD = v }) },
				},
			}),
			settingItem(cx, app, "limits.swarm-time", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsLimitsSwarmTime(cx) },
				DetailFunc: func() string { return locales.SettingsLimitsSwarmTimeDetail(cx) },
				Control: motion.Select[int]{
					TestID:    "settings-limits-swarm-minutes",
					LabelFunc: func() string { return locales.SettingsLimitsSwarmTime(cx) },
					Value:     func() int { return cfg().SwarmMinuteCap() },
					OptionsFunc: func() []ui.Option[int] {
						return limitOptions(limitSwarmMinuteChoices, cfg().SwarmMinuteCap(), func(v int) string { return locales.SettingsLimitsMinutes(cx, v) })
					},
					OnChange: func(v int) { set(func(c *protocol.DaemonConfig) { c.SwarmMaxMinutes = v }) },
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
