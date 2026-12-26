package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// goalChip is the strip above the composer for a session with a goal: its status and objective, the turns, tokens and running time against the goal's limits, why it stopped, and the pause, resume and clear actions (Cindy's GoalIndicator).
func goalChip(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	goal := func() *protocol.SessionGoal {
		if ag := app.Session(sessionID()); ag != nil {
			return ag.Goal
		}
		return nil
	}
	return core.Show{
		When: func() bool { return goal() != nil },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			now := core.NewSignal(cx, time.Now())
			ticker := time.NewTicker(time.Second)
			done := make(chan struct{})
			go func() {
				for {
					select {
					case t := <-ticker.C:
						cx.Post(func() { now.Set(t) })
					case <-done:
						return
					}
				}
			}()
			cx.Cleanup(func() {
				ticker.Stop()
				close(done)
			})
			current := func() protocol.SessionGoal {
				if g := goal(); g != nil {
					return *g
				}
				return protocol.SessionGoal{}
			}
			tone := func() core.Color {
				switch current().Status {
				case protocol.GoalBlocked:
					return theme.StatusDanger(cx.Dark())
				case protocol.GoalPaused, protocol.GoalBudgetLimited, protocol.GoalUsageLimited:
					return theme.StatusWarning(cx.Dark())
				}
				return colors.Accent()
			}
			note := func() string { return workspace.GoalNote(cx, current()) }
			return core.View{
				TestID: "goal-chip",
				Style: core.Style{
					Width:        core.Pct(100),
					MaxWidth:     app.Chat.MaxWidth(760),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      core.Edges{Top: 6, Right: 6, Bottom: 6, Left: 12},
					CornerRadius: 10,
					BorderWidth:  1,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Raised(), BorderColor: tone()}
				},
				Children: []core.Node{
					theme.Icon(lucide.Goal, 15, tone),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Text{
										TestID:      "goal-chip-status",
										ContentFunc: func() string { return workspace.GoalStatusLabel(cx, current().Status) },
										Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink},
										StyleFunc:   func() core.Style { return core.Style{Color: tone()} },
									},
									core.Text{
										TestID:      "goal-chip-objective",
										ContentFunc: func() string { return current().Objective },
										MaxLines:    1,
										Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
								},
							},
							core.Text{
								TestID:      "goal-chip-progress",
								ContentFunc: func() string { return workspace.GoalProgress(cx, current(), now.Get()) },
								Style:       core.Style{FontSize: 11.5},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
							core.Show{
								When: func() bool { return note() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "goal-chip-note",
										ContentFunc: note,
										MaxLines:    2,
										Style:       core.Style{FontSize: 11.5},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { s := current().Status; return s == protocol.GoalActive || s == protocol.GoalUsageLimited },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "goal-pause",
										TextFunc: func() string { return locales.GoalPause(cx) },
										Icon:     lucide.Pause,
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.SetSessionGoalPaused(sessionID(), true) },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "goal-resume",
										TextFunc: func() string { return locales.GoalResume(cx) },
										Icon:     lucide.Play,
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.SetSessionGoalPaused(sessionID(), false) },
									}
								},
							},
							motion.IconButton{
								TestID:    "goal-clear",
								Icon:      lucide.X,
								Size:      24,
								LabelFunc: func() string { return locales.GoalClear(cx) },
								OnPress:   func() { app.ClearSessionGoal(sessionID()) },
							},
						},
					},
				},
			}
		},
	}
}
