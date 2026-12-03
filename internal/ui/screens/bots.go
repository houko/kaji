package screens

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// BotsScreen presents Orca's bot-first home surface over Kaji agents. It keeps attention items above the working fleet and gives the next action a single tap. Its sections come from the inbox's agent projection (state.InboxAgents), so Bots and the sidebar inbox agree on who needs the user.
func BotsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	split := core.NewMemoFunc(cx, func() [2][]protocol.AgentSnapshot {
		needs, working := state.InboxAgents(app.Agents.Get(), app.Workspaces.Get(), time.Now())
		return [2][]protocol.AgentSnapshot{needs, working}
	}, nil)
	needsYou := func() []protocol.AgentSnapshot { return split.Get()[0] }
	working := func() []protocol.AgentSnapshot { return split.Get()[1] }
	reason := func(a protocol.AgentSnapshot) string {
		if protocol.AgentNeedsInput(a) {
			return locales.BotsPendingCount(cx, max(1, len(a.PendingPermissions)+len(a.PendingQuestions)))
		}
		if a.AttentionReason == protocol.AttentionError {
			return locales.BotsUnreadError(cx)
		}
		return locales.BotsUnreadFinish(cx)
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
								theme.ProviderMark{Provider: item().Provider, Extends: app.ProviderExtends(item().Provider), Size: 18},
								core.View{Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
									core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
									core.Text{ContentFunc: func() string { return item().Provider + " · " + string(item().Status) }, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
								}},
							},
						},
						ui.Button{TextFunc: func() string { return locales.BotsOpen(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { app.SelectAgent(item().ID); app.SelectWorkspace(item().WorkspaceID) }},
					},
				},
				core.Show{When: func() bool { return urgent }, Then: func(cx *core.Scope) core.Node {
					t := ui.Textf(func() string { return reason(item()) }, 12, ui.Regular, colors.Muted)
					t.TestID = "bots-reason-" + item().ID
					return t
				}},
			},
		}
	}

	section := func(id string, title func() string, list func() []protocol.AgentSnapshot, urgent bool) core.Node {
		return core.View{TestID: id, Style: core.Style{Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				ui.Textf(title, 14, ui.Semibold, colors.Text),
				ui.Badge{TextFunc: func() string { return fmt.Sprintf("%d", len(list())) }},
			}},
			core.Show{When: func() bool { return len(list()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return ui.Textf(func() string { return locales.BotsEmpty(cx) }, 12, ui.Regular, colors.Muted)
			}},
			core.Each(list, func(a protocol.AgentSnapshot) string { return a.ID }, func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
				return agentCard(item, urgent)
			}),
		}}
	}

	return core.View{
		TestID: "screen-bots",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Bot, func() string { return locales.ShellNavBots(cx) }, ui.Button{
				TestID: "bots-new-chat", TextFunc: func() string { return locales.AgentNew(cx) }, Icon: lucide.Plus, Variant: ui.ButtonPrimary, Size: ui.SizeSmall,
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
								ui.Textf(func() string { return locales.BotsHeadline(cx) }, 22, ui.Semibold, colors.Text),
								ui.Textf(func() string { return locales.BotsSubtitle(cx) }, 13, ui.Regular, colors.Muted),
							}},
							section("bots-needs-you", func() string { return locales.InboxNeedsYou(cx) }, needsYou, true),
							section("bots-working", func() string { return locales.InboxWorking(cx) }, working, false),
							core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
								ui.Button{TextFunc: func() string { return locales.NavFleet(cx) }, Icon: lucide.LayoutGrid, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.ActiveNav.Set(state.NavFleet) }},
								ui.Button{TextFunc: func() string { return locales.FleetLaunchArena(cx) }, Icon: lucide.GitFork, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.ArenaLauncherOpen.Set(true) }},
							}},
						},
					},
				},
			},
		},
	}
}
