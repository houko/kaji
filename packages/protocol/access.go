package protocol

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// DaemonPermission is a semantic authority a principal or session may hold, mirroring Paseo's daemon-permissions.ts. RPC names are not authority: every session operation maps to one of these.
type DaemonPermission string

const (
	PermDaemonRead       DaemonPermission = "daemon.read"
	PermDaemonManage     DaemonPermission = "daemon.manage"
	PermTunnelManage     DaemonPermission = "tunnel.manage"
	PermAccessManage     DaemonPermission = "access.manage"
	PermWorkspaceRead    DaemonPermission = "workspace.read"
	PermWorkspaceWrite   DaemonPermission = "workspace.write"
	PermWorkspaceManage  DaemonPermission = "workspace.manage"
	PermAutomationManage DaemonPermission = "automation.manage"
	PermHubExecute       DaemonPermission = "hub.execute"
)

// AllDaemonPermissions lists every permission in canonical order; owner sessions hold all of them.
var AllDaemonPermissions = []DaemonPermission{
	PermDaemonRead,
	PermDaemonManage,
	PermTunnelManage,
	PermAccessManage,
	PermWorkspaceRead,
	PermWorkspaceWrite,
	PermWorkspaceManage,
	PermAutomationManage,
	PermHubExecute,
}

// InvitationTokenPrefix identifies a single-use token. A background client must not redeem it unless it keeps the credential issued in return.
const InvitationTokenPrefix = "kji_inv_"

// AccessPreset names a UI preset that expands into explicit permissions. Presets are never persisted as roles.
type AccessPreset string

const (
	PresetOwner    AccessPreset = "owner"
	PresetOperator AccessPreset = "operator"
	PresetViewer   AccessPreset = "viewer"
)

// AccessPresets lists the presets in display order.
var AccessPresets = []AccessPreset{PresetOwner, PresetOperator, PresetViewer}

// PresetPermissions expands a preset into its explicit permission list.
func PresetPermissions(p AccessPreset) ([]DaemonPermission, error) {
	switch p {
	case PresetOwner:
		return slices.Clone(AllDaemonPermissions), nil
	case PresetOperator:
		return []DaemonPermission{PermDaemonRead, PermWorkspaceRead, PermWorkspaceWrite, PermWorkspaceManage, PermAutomationManage}, nil
	case PresetViewer:
		return []DaemonPermission{PermDaemonRead, PermWorkspaceRead}, nil
	}
	return nil, fmt.Errorf("unknown access preset %q", p)
}

// PresetFor returns the preset whose expansion equals perms exactly, or "" for a custom set.
func PresetFor(perms []DaemonPermission) AccessPreset {
	norm := NormalizePermissions(perms)
	for _, p := range AccessPresets {
		want, _ := PresetPermissions(p)
		if slices.Equal(norm, want) {
			return p
		}
	}
	return ""
}

// ParseDaemonPermissions validates and deduplicates raw permission names.
func ParseDaemonPermissions(values []string) ([]DaemonPermission, error) {
	out := make([]DaemonPermission, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		p := DaemonPermission(v)
		if !slices.Contains(AllDaemonPermissions, p) {
			return nil, fmt.Errorf("invalid daemon permission %q", v)
		}
		out = append(out, p)
	}
	return NormalizePermissions(out), nil
}

// NormalizePermissions deduplicates perms, drops unknown values, and sorts them in canonical order.
func NormalizePermissions(perms []DaemonPermission) []DaemonPermission {
	out := make([]DaemonPermission, 0, len(perms))
	for _, p := range AllDaemonPermissions {
		if slices.Contains(perms, p) {
			out = append(out, p)
		}
	}
	return out
}

// Access-control session messages. Connected-client listing keeps Paseo's wire name.
const (
	MsgDaemonClientsListReq      = "daemon.clients.list.request"
	MsgDaemonClientsListResp     = "daemon.clients.list.response"
	MsgAccessPrincipalsListReq   = "access.principals.list.request"
	MsgAccessPrincipalsListResp  = "access.principals.list.response"
	MsgAccessPrincipalUpdateReq  = "access.principal.update.request"
	MsgAccessPrincipalUpdateResp = "access.principal.update.response"
	MsgAccessPrincipalRevokeReq  = "access.principal.revoke.request"
	MsgAccessPrincipalRevokeResp = "access.principal.revoke.response"
	MsgAccessInvitesListReq      = "access.invitations.list.request"
	MsgAccessInvitesListResp     = "access.invitations.list.response"
	MsgAccessInviteCreateReq     = "access.invitation.create.request"
	MsgAccessInviteCreateResp    = "access.invitation.create.response"
	MsgAccessInviteRevokeReq     = "access.invitation.revoke.request"
	MsgAccessInviteRevokeResp    = "access.invitation.revoke.response"
)

// OwnerPrincipalID identifies the daemon owner: password, local credential, or unprotected local access.
const OwnerPrincipalID = "owner"

// SessionAccess is the principal and permissions a hello was admitted with.
type SessionAccess struct {
	PrincipalID string             `json:"principalId"`
	Permissions []DaemonPermission `json:"permissions"`
}

// Allows reports whether the session holds perm; a nil access (an older daemon) allows nothing.
func (a *SessionAccess) Allows(perm DaemonPermission) bool {
	return a != nil && slices.Contains(a.Permissions, perm)
}

// ConnectedClient summarizes one live socket session for daemon.clients.list and daemon.clients.changed (Paseo DaemonSessionSummary).
type ConnectedClient struct {
	SessionID        string             `json:"sessionId"`
	ClientID         string             `json:"clientId,omitempty"`
	Name             string             `json:"name,omitempty"`
	Platform         string             `json:"platform,omitempty"`
	ClientType       ClientType         `json:"clientType,omitempty"`
	AppVersion       string             `json:"appVersion,omitempty"`
	PrincipalID      string             `json:"principalId"`
	PrincipalName    string             `json:"principalName,omitempty"`
	Transport        string             `json:"transport"` // SessionTransport*: "local", "direct", "tailscale", or "via"
	RemoteAddr       string             `json:"remoteAddr,omitempty"`
	Permissions      []DaemonPermission `json:"permissions"`
	ConnectedAt      time.Time          `json:"connectedAt"`
	IsCurrentSession bool               `json:"isCurrentSession"`
	ViaHostLink      bool               `json:"viaHostLink,omitempty"`
}

// AccessPrincipal is a durable identity created by redeeming a pairing invitation or by connecting an outside MCP client.
type AccessPrincipal struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Permissions []DaemonPermission `json:"permissions"`
	CreatedAt   time.Time          `json:"createdAt"`
	LastSeenAt  *time.Time         `json:"lastSeenAt,omitempty"`
	InvitedBy   string             `json:"invitedBy,omitempty"`
	ClientType  ClientType         `json:"clientType,omitempty"`
	Online      bool               `json:"online,omitempty"`
	// Kind is PrincipalKindMCPClient for an outside MCP client, PrincipalKindWebLink for a link to the control pages, empty for a paired device.
	Kind string `json:"kind,omitempty"`
	// MaxSessionMode caps the generic mode (plan, default or full-access) of sessions the principal starts over MCP; see SessionModeCeiling.
	MaxSessionMode string     `json:"maxSessionMode,omitempty"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
}

// PairingInvitation is an expiring, single-use exchange that creates a principal and credential with the permissions chosen by its issuer.
type PairingInvitation struct {
	ID          string             `json:"id"`
	Label       string             `json:"label,omitempty"`
	Permissions []DaemonPermission `json:"permissions"`
	CreatedAt   time.Time          `json:"createdAt"`
	ExpiresAt   time.Time          `json:"expiresAt"`
	CreatedBy   string             `json:"createdBy,omitempty"`
}

// CreateInvitationRequest creates a pairing invitation; Preset is used when Permissions is empty.
type CreateInvitationRequest struct {
	Label       string             `json:"label,omitempty"`
	Preset      AccessPreset       `json:"preset,omitempty"`
	Permissions []DaemonPermission `json:"permissions,omitempty"`
	TTLSeconds  int                `json:"ttlSeconds,omitempty"`
}

// CreateInvitationResponse carries the one-time invitation secret embedded in a pairing offer and link.
type CreateInvitationResponse struct {
	Invitation PairingInvitation `json:"invitation"`
	Offer      PairingOffer      `json:"offer"`
	Link       string            `json:"link,omitempty"`
}

// UpdatePrincipalRequest replaces a principal's grants; live sessions are narrowed immediately.
type UpdatePrincipalRequest struct {
	PrincipalID string             `json:"principalId"`
	Name        string             `json:"name,omitempty"`
	Permissions []DaemonPermission `json:"permissions"`
}

// AccessIDRequest targets a principal or invitation by ID.
type AccessIDRequest struct {
	ID string `json:"id"`
}
