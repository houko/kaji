package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentMoveCardRow is the one line of a move card: its icon, its text and its actions.
func agentMoveCardRow(cx *core.Scope, testID string, icon func() *core.SVG, accent func() core.Color, text func() string, actions ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: testID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
		Children: append([]core.Node{
			theme.Icon(icon, 16, accent),
			core.Text{
				TestID:      testID + "-text",
				ContentFunc: text,
				Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
			},
		}, actions...),
	}
}

// agentMovedCard is the attention slot's card of the selected agent once it moved to another host: it stays read-only here, with a way to open it there.
func agentMovedCard(cx *core.Scope, app *state.AppState, agentID string) core.Node {
	colors := ui.ColorsOf(cx)
	movedTo := func() (serverID, movedID, host string, ok bool) {
		if ag := app.Agent(agentID); ag != nil {
			return protocol.AgentMovedTo(*ag)
		}
		return "", "", "", false
	}
	host := func() string { _, _, h, _ := movedTo(); return h }
	return agentMoveCardRow(cx, "agent-moved-banner", lucide.ArrowRightLeft, colors.Border,
		func() string { return locales.AgentMovedBanner(cx, host()) },
		motion.Action{
			TestID:   "agent-moved-open",
			TextFunc: func() string { return locales.AgentMoveOpen(cx, host()) },
			Icon:     lucide.ExternalLink,
			Variant:  ui.ButtonSecondary,
			Size:     ui.SizeSmall,
			OnPress: func() {
				if serverID, movedID, _, ok := movedTo(); ok {
					app.AgentMove.OpenMovedAgent(serverID, movedID)
				}
			},
		})
}

// agentMoveProposalCard is the attention slot's card of an agent that asked to move with request_agent_move, as T3 Code's move card: the user reviews the move in the Continue on host sheet or declines it.
func agentMoveProposalCard(cx *core.Scope, app *state.AppState, agentID string) core.Node {
	colors := ui.ColorsOf(cx)
	p := func() protocol.AgentMoveProposal {
		if ag := app.Agent(agentID); ag != nil && ag.MoveProposal != nil {
			return *ag.MoveProposal
		}
		return protocol.AgentMoveProposal{}
	}
	return agentMoveCardRow(cx, "agent-move-proposal", lucide.ArrowRightLeft, colors.Accent,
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
		motion.Action{
			TestID:   "agent-move-proposal-dismiss",
			TextFunc: func() string { return locales.AgentMoveProposalDismiss(cx) },
			Variant:  ui.ButtonGhost,
			Size:     ui.SizeSmall,
			OnPress:  func() { app.AgentMove.DismissProposal(agentID) },
		},
		motion.Action{
			TestID:   "agent-move-proposal-review",
			TextFunc: func() string { return locales.AgentMoveProposalReview(cx) },
			Variant:  ui.ButtonPrimary,
			Size:     ui.SizeSmall,
			OnPress:  func() { app.AgentMove.Review(agentID, p()) },
		})
}
