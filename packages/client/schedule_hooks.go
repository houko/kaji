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

// SetWebhookSecret stores the signing secret that the endpoint's sender made (protocol.WebhookSenderSecret).
func (c *Client) SetWebhookSecret(ctx context.Context, endpointID, secret string) error {
	return c.Call(ctx, protocol.MsgScheduleHookSecretReq, protocol.WebhookSecretRequest{EndpointID: endpointID, Secret: secret}, nil)
}

// WebhookLog lists an endpoint's latest deliveries, newest first.
func (c *Client) WebhookLog(ctx context.Context, endpointID string) ([]protocol.WebhookDelivery, error) {
	var out []protocol.WebhookDelivery
	return out, c.Call(ctx, protocol.MsgScheduleHookLogReq, protocol.WebhookEndpointRequest{EndpointID: endpointID}, &out)
}

// TestWebhook sends a signed test delivery to the endpoint's URL; it starts nothing.
func (c *Client) TestWebhook(ctx context.Context, endpointID, event string) (protocol.WebhookTest, error) {
	var out protocol.WebhookTest
	return out, c.Call(ctx, protocol.MsgScheduleHookTestReq, protocol.WebhookTestRequest{EndpointID: endpointID, Event: event}, &out)
}
