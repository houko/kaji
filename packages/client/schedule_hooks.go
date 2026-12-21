package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ScheduleHooks lists the inbound webhook endpoints of schedules and workflows with their URLs.
func (c *Client) ScheduleHooks(ctx context.Context) ([]protocol.WebhookEndpoint, error) {
	var out []protocol.WebhookEndpoint
	return out, c.Call(ctx, protocol.MsgScheduleHooksReq, nil, &out)
}

// WebhookSecret returns an endpoint's signing secret, which is shown only once; rotate replaces it with a new one and returns that instead.
func (c *Client) WebhookSecret(ctx context.Context, endpointID string, rotate bool) (protocol.WebhookSecret, error) {
	var out protocol.WebhookSecret
	return out, c.Call(ctx, protocol.MsgScheduleHookSecretReq, protocol.WebhookSecretRequest{EndpointID: endpointID, Rotate: rotate}, &out)
}
