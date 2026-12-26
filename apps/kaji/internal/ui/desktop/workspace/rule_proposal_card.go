package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// ruleProposalCard is the attention slot's card of a rule that a session offers for the project's later sessions: the user reviews it in the rule dialog, where it can be edited and adopted, or declines it here.
func ruleProposalCard(cx *core.Scope, app *state.AppState, sessionID, proposalID string) core.Node {
	colors := ui.ColorsOf(cx)
	reviewing := core.NewSignal(cx, false)
	proposal := workspace.RuleProposal(app, sessionID, proposalID)
	resolve := func() { app.ResolveRuleProposal(sessionID, proposalID) }
	return core.View{
		TestID: "rule-proposal",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8},
				Children: []core.Node{
					core.View{Style: core.Style{Padding: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.BookOpen, 16, colors.Accent)}},
					core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
						theme.Textf(func() string { return locales.RuleProposalTitle(cx) }, 13, ui.Medium, colors.Text),
						core.Text{TestID: "rule-proposal-text", ContentFunc: func() string { return proposal().Text }, MaxLines: 4, Style: core.Style{FontSize: 13, LineHeight: 18}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
						core.Text{TestID: "rule-proposal-reason", ContentFunc: func() string { return proposal().Reason }, MaxLines: 2, Style: core.Style{FontSize: 12, LineHeight: 17}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
					}},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					motion.Action{TestID: "rule-proposal-decline", TextFunc: func() string { return locales.RuleProposalDecline(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: resolve},
					motion.Action{TestID: "rule-proposal-review", TextFunc: func() string { return locales.TaskRuleReview(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { reviewing.Set(true) }},
				},
			},
			workspace.RuleProposalReview(app, sessionID, proposal, reviewing, resolve),
		},
	}
}
