package workspace

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RuleProposal is the rule session sessionID offers as proposalID (tracked), or an empty one once it is settled.
func RuleProposal(app *state.AppState, sessionID, proposalID string) func() protocol.RuleProposal {
	return func() protocol.RuleProposal {
		if ag := app.Session(sessionID); ag != nil {
			if i := slices.IndexFunc(ag.RuleProposals, func(p protocol.RuleProposal) bool { return p.ID == proposalID }); i >= 0 {
				return ag.RuleProposals[i]
			}
		}
		return protocol.RuleProposal{}
	}
}

// RuleProposalReview is the dialog of a proposed rule while reviewing is on. Whatever it ends with settles the proposal: a rule, nothing, or a suggestion kept in the settings for later.
func RuleProposalReview(app *state.AppState, sessionID string, proposal func() protocol.RuleProposal, reviewing *core.Signal[bool], resolve func()) core.Node {
	return core.Show{When: reviewing.Get, Then: func(cx *core.Scope) core.Node {
		ag := core.Untracked(cx, func() *protocol.SessionSnapshot { return app.Session(sessionID) })
		if ag == nil {
			return core.Group(nil)
		}
		return RuleDialog(cx, app, app.ProposedRule(ag, core.Untracked(cx, proposal)), func() {
			reviewing.Set(false)
			resolve()
		})
	}}
}
