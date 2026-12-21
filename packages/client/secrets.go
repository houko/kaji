package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListSecrets names the secrets of one scope; values never leave the daemon.
func (c *Client) ListSecrets(ctx context.Context, scope protocol.SecretScope, scopeID string) ([]protocol.SecretInfo, error) {
	var out protocol.SecretListResponse
	err := c.Call(ctx, protocol.MsgSecretListReq, protocol.SecretListRequest{Scope: scope, ScopeID: scopeID}, &out)
	return out.Secrets, err
}

// SetSecret adds a secret or replaces its value.
func (c *Client) SetSecret(ctx context.Context, req protocol.SecretSetRequest) (protocol.SecretInfo, error) {
	var out protocol.SecretSetResponse
	err := c.Call(ctx, protocol.MsgSecretSetReq, req, &out)
	return out.Secret, err
}

// DeleteSecret removes a secret and reports whether it existed.
func (c *Client) DeleteSecret(ctx context.Context, scope protocol.SecretScope, scopeID, name string) (bool, error) {
	var out protocol.SecretDeleteResponse
	err := c.Call(ctx, protocol.MsgSecretDeleteReq, protocol.SecretDeleteRequest{Scope: scope, ScopeID: scopeID, Name: name}, &out)
	return out.Deleted, err
}
