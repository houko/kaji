package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ResolveRuleProposal takes a rule that a session proposed off the session, once the user adopted or declined it.
func (c *Client) ResolveRuleProposal(ctx context.Context, sessionID, proposalID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionRuleProposalResolveReq, protocol.SessionRuleProposalResolveRequest{SessionID: sessionID, ProposalID: proposalID}, &out)
	return out, err
}
