package protocol

import "time"

// Session rule proposal requests: a client that stored or declined a rule a session proposed takes the proposal off the session. The response is the updated SessionSnapshot.
const (
	MsgSessionRuleProposalResolveReq  = "session.rule_proposal.resolve.request"
	MsgSessionRuleProposalResolveResp = "session.rule_proposal.resolve.response"
)

const (
	// MaxRuleProposals is how many proposals of a session wait for the user at a time.
	MaxRuleProposals = 3
	// MaxRuleProposalChars and MaxRuleProposalReasonChars bound a proposed rule and its reason, which the user is to read in full.
	MaxRuleProposalChars       = 600
	MaxRuleProposalReasonChars = 300
)

// RuleProposal is something a session learned about its project and offers as a rule for later sessions. It has no effect until the user adopts it: the client then stores it as a task rule (AppliedRule), and new sessions get it in their instructions.
type RuleProposal struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"createdAt"`
}

// SessionRuleProposalResolveRequest takes a proposal off a session, whether the user adopted it or not.
type SessionRuleProposalResolveRequest struct {
	SessionID  string `json:"sessionId"`
	ProposalID string `json:"proposalId"`
}
