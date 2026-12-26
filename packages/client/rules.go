package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListRules returns the rules the daemon gives to new sessions, with those that were deleted.
func (c *Client) ListRules(ctx context.Context) ([]protocol.StoredRule, error) {
	var out protocol.RuleListResponse
	err := c.Call(ctx, protocol.MsgRuleListReq, struct{}{}, &out)
	return out.Rules, err
}

// SaveRule adds a rule or replaces it with a newer version, and returns the rule as the daemon has it then.
func (c *Client) SaveRule(ctx context.Context, r protocol.StoredRule) (protocol.StoredRule, error) {
	var out protocol.RuleSaveResponse
	err := c.Call(ctx, protocol.MsgRuleSaveReq, protocol.RuleSaveRequest{Rule: r}, &out)
	return out.Rule, err
}

func (c *Client) DeleteRule(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgRuleDeleteReq, protocol.RuleDeleteRequest{ID: id}, nil)
}
