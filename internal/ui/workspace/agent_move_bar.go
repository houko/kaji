package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// agentMoveBar sits above the composer for an agent that moved to another host, which stays read-only here with a way to open it there, or for an agent that asked to move with request_agent_move, as T3 Code's move card: the user reviews the move in the Continue on host sheet or declines it.
func agentMoveBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	card := func(testID string, icon func() *core.SVG, accent func() core.Color, text func() string, actions ...core.Node) core.Node {
		return core.View{
			TestID: testID,
			Style:  core.Style{Padding: core.Symmetric(8, 16), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:        core.Pct(100),
						MaxWidth:     core.Pt(760),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Wrap:         core.Wrap,
						Gap:          8,
						Padding:      core.Symmetric(10, 12),
						CornerRadius: 10,
						BorderWidth:  1,
					},
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Raised(), BorderColor: accent()}
					},
					Children: append([]core.Node{
						ui.Icon(icon, 16, accent),
						core.Text{
							TestID:      testID + "-text",
							ContentFunc: text,
							Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
					}, actions...),
				},
			},
		}
	}
	movedTo := func() (serverID, agentID, host string, ok bool) {
		if ag := app.SelectedAgent(); ag != nil {
			return protocol.AgentMovedTo(*ag)
		}
		return "", "", "", false
	}
	proposal := func() *protocol.AgentMoveProposal {
		if ag := app.SelectedAgent(); ag != nil {
			return ag.MoveProposal
		}
		return nil
	}
	return core.Group{
		core.Show{
			When: app.SelectedAgentMoved,
			Then: func(cx *core.Scope) core.Node {
				host := func() string { _, _, h, _ := movedTo(); return h }
				return card("agent-moved-banner", lucide.ArrowRightLeft, colors.Border,
					func() string { return locales.AgentMovedBanner(cx, host()) },
					ui.Button{
						TestID:   "agent-moved-open",
						TextFunc: func() string { return locales.AgentMoveOpen(cx, host()) },
						Icon:     lucide.ExternalLink,
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							if serverID, agentID, _, ok := movedTo(); ok {
								app.AgentMove.OpenMovedAgent(serverID, agentID)
							}
						},
					})
			},
		},
		core.Show{
			When: func() bool { return proposal() != nil && !app.SelectedAgentMoved() },
			Then: func(cx *core.Scope) core.Node {
				p := func() protocol.AgentMoveProposal {
					if pr := proposal(); pr != nil {
						return *pr
					}
					return protocol.AgentMoveProposal{}
				}
				return card("agent-move-proposal", lucide.ArrowRightLeft, colors.Accent,
					func() string {
						pr := p()
						text := locales.AgentMoveProposalMove(cx, pr.HostName)
						if pr.Mode == protocol.AgentMoveModeCopy {
							text = locales.AgentMoveProposalCopy(cx, pr.HostName)
						}
						if pr.Reason != "" {
							text += " " + pr.Reason
						}
						return text
					},
					ui.Button{
						TestID:   "agent-move-proposal-dismiss",
						TextFunc: func() string { return locales.AgentMoveProposalDismiss(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress: func() {
							if ag := app.SelectedAgent(); ag != nil {
								app.AgentMove.DismissProposal(ag.ID)
							}
						},
					},
					ui.Button{
						TestID:   "agent-move-proposal-review",
						TextFunc: func() string { return locales.AgentMoveProposalReview(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							if ag := app.SelectedAgent(); ag != nil {
								app.AgentMove.Review(ag.ID, p())
							}
						},
					})
			},
		},
	}
}
