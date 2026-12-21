package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListPrincipals returns paired devices and their grants.
func (c *Client) ListPrincipals(ctx context.Context) ([]protocol.AccessPrincipal, error) {
	var out []protocol.AccessPrincipal
	return out, c.Call(ctx, protocol.MsgAccessPrincipalsListReq, nil, &out)
}

// UpdatePrincipal replaces a paired device's grants (and optionally its name).
func (c *Client) UpdatePrincipal(ctx context.Context, req protocol.UpdatePrincipalRequest) (protocol.AccessPrincipal, error) {
	var out protocol.AccessPrincipal
	return out, c.Call(ctx, protocol.MsgAccessPrincipalUpdateReq, req, &out)
}

// RevokePrincipal deletes a paired device's credentials and disconnects its sessions.
func (c *Client) RevokePrincipal(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgAccessPrincipalRevokeReq, protocol.AccessIDRequest{ID: id}, nil)
}

// ListInvitations returns pending pairing invitations.
func (c *Client) ListInvitations(ctx context.Context) ([]protocol.PairingInvitation, error) {
	var out []protocol.PairingInvitation
	return out, c.Call(ctx, protocol.MsgAccessInvitesListReq, nil, &out)
}

// CreateInvitation issues a single-use pairing invitation and returns its pairing offer and link.
func (c *Client) CreateInvitation(ctx context.Context, req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, error) {
	var out protocol.CreateInvitationResponse
	return out, c.Call(ctx, protocol.MsgAccessInviteCreateReq, req, &out)
}

// RevokeInvitation cancels a pending pairing invitation.
func (c *Client) RevokeInvitation(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgAccessInviteRevokeReq, protocol.AccessIDRequest{ID: id}, nil)
}

// CreateMCPClient creates a scoped, expiring sign-in for an outside MCP client and returns its one-time token and setup commands.
func (c *Client) CreateMCPClient(ctx context.Context, req protocol.CreateMCPClientRequest) (protocol.CreateMCPClientResponse, error) {
	var out protocol.CreateMCPClientResponse
	return out, c.Call(ctx, protocol.MsgAccessMCPClientCreateReq, req, &out)
}
