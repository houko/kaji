package screens

import (
	"fmt"
	"sort"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/pkg/protocol"
)

// BotsScreen presents Orca's bot-first home surface over Kaji agents. It keeps
// attention items above the working fleet and gives the next action a single tap.
func BotsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	needsYou := func() []protocol.AgentSnapshot {
		out := make([]protocol.AgentSnapshot, 0)
		for _, agent := range app.Agents.Get() {
			if !agent.Archived && (agent.AttentionRequired || len(agent.PendingPermissions) > 0 || len(agent.PendingQuestions) > 0) {
				out = append(out, agent)
			}
		}
		return out
	}
	working := func() []protocol.AgentSnapshot {
		out := make([]protocol.AgentSnapshot, 0)
		for _, agent := range app.Agents.Get() {
			if !agent.Archived && (agent.Status == protocol.AgentStatusRunning || agent.Status == protocol.AgentStatusInitializing) {
				out = append(out, agent)
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
		return out
	}

	agentCard := func(item func() protocol.AgentSnapshot, urgent bool) core.Node {
		return core.View{
			Style: core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
			StyleFunc: func() core.Style {
				border := colors.Line()
				if urgent {
					border = theme.StatusWarning(cx.Dark())
				}
				return core.Style{Background: colors.Surface(), BorderColor: border}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 999}, StyleFunc: func() core.Style {
									if urgent {
										return core.Style{Background: theme.DotWarning(cx.Dark())}
									}
									return core.Style{Background: theme.DotRunning(cx.Dark())}
								}},
								core.View{Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
									core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
									core.Text{ContentFunc: func() string { return item().Provider + " · " + string(item().Status) }, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
								}},
							},
						},
						ui.Button{Text: "Open", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { app.SelectAgent(item().ID); app.SelectWorkspace(item().WorkspaceID) }},
					},
				},
				core.Show{When: func() bool { return urgent }, Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string {
						a := item()
						return fmt.Sprintf("%d permission or question item(s) need a response", len(a.PendingPermissions)+len(a.PendingQuestions))
					}, 12, ui.Regular, colors.Muted)
				}},
			},
		}
	}

	section := func(id, title string, list func() []protocol.AgentSnapshot, urgent bool) core.Node {
		return core.View{TestID: id, Style: core.Style{Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				ui.Text(title, 14, ui.Semibold, colors.Text),
				ui.Badge{TextFunc: func() string { return fmt.Sprintf("%d", len(list())) }},
			}},
			core.Show{When: func() bool { return len(list()) == 0 }, Then: func(cx *core.Scope) core.Node { return ui.Text("Nothing here", 12, ui.Regular, colors.Muted) }},
			core.Each(list, func(a protocol.AgentSnapshot) string { return a.ID }, func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
				return agentCard(item, urgent)
			}),
		}}
	}

	return core.View{
		TestID: "screen-bots",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Bot, func() string { return "Agent Bots" }, ui.Button{
				TestID: "bots-new-chat", Text: "New agent chat", Icon: lucide.Plus, Variant: ui.ButtonPrimary, Size: ui.SizeSmall,
				OnPress: func() {
					app.ActiveNav.Set(state.NavWorkspace)
					app.ActivePane.Set(state.PaneChat)
					app.SelectedAgentID.Set("")
				},
			}),
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(20), Gap: 18, MaxWidth: core.Pt(900), Width: core.Pct(100), AlignSelf: core.AlignCenter},
						Children: []core.Node{
							core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
								ui.Textf(func() string { return "Your agent workspace" }, 22, ui.Semibold, colors.Text),
								ui.Textf(func() string { return "Keep the bots that need you close, then watch the rest work in parallel." }, 13, ui.Regular, colors.Muted),
							}},
							section("bots-needs-you", "Needs you", needsYou, true),
							section("bots-working", "Working now", working, false),
							core.View{TestID: "bots-up-next", Style: core.Style{Gap: 8}, Children: []core.Node{
								ui.Textf(func() string { return "Up next" }, 14, ui.Semibold, colors.Text),
								core.Show{When: func() bool { return len(app.Schedules.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
									return ui.Textf(func() string { return "No automations scheduled." }, 12, ui.Regular, colors.Muted)
								}},
								core.Each(app.Schedules.Get, func(schedule protocol.Schedule) string { return schedule.ID }, func(cx *core.Scope, item func() protocol.Schedule, _ func() int) core.Node {
									return core.View{Style: core.Style{Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1, Gap: 2}, StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Line()} }, Children: []core.Node{
										core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{ui.Textf(func() string { return item().Name }, 12.5, ui.Medium, colors.Text), ui.Badge{TextFunc: func() string { return item().CadenceLabel() }}}},
										ui.Textf(func() string {
											if item().NextRunAt != nil {
												return item().NextRunAt.Format("Jan 2 · 15:04")
											}
											return "Paused"
										}, 11.5, ui.Regular, colors.Muted),
									}}
								}),
							}},
							core.View{TestID: "bots-memory", Style: core.Style{Gap: 8}, Children: []core.Node{
								ui.Textf(func() string { return "Bot memory" }, 14, ui.Semibold, colors.Text),
								ui.Textf(func() string { return "Keep durable instructions and context in reviewable Markdown files." }, 12, ui.Regular, colors.Muted),
								core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
									ui.Button{TestID: "bots-open-soul", Text: "Open SOUL.md", Icon: lucide.FileText, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.OpenFile("SOUL.md") }},
									ui.Button{TestID: "bots-open-memory", Text: "Open MEMORY.md", Icon: lucide.BookOpen, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.OpenFile("MEMORY.md") }},
								}},
							}},
							core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
								ui.Button{Text: "Open Fleet", Icon: lucide.LayoutGrid, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.ActiveNav.Set(state.NavFleet) }},
								ui.Button{Text: "Create parallel worktrees", Icon: lucide.GitFork, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.ArenaLauncherOpen.Set(true) }},
							}},
						},
					},
				},
			},
		},
	}
}
