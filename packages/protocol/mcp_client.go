package protocol

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

// Outside agents (Claude Code, Codex CLI or any MCP client) reach the daemon's /mcp/sessions endpoint with a bearer credential bound to an access principal, ported from T3 Code's docs/user/outside-agents.md. The principal's permissions decide which MCP tools it sees and calls, and its session mode ceiling caps the modes of sessions it starts.

const (
	MsgAccessMCPClientCreateReq  = "access.mcp_client.create.request"
	MsgAccessMCPClientCreateResp = "access.mcp_client.create.response"
)

// PrincipalKindMCPClient marks a principal created for an outside MCP client rather than by redeeming a pairing invitation.
const PrincipalKindMCPClient = "mcp_client"

// Generic session modes every provider maps onto its own permission modes.
const (
	SessionModePlan       = "plan"
	SessionModeDefault    = "default"
	SessionModeFullAccess = "full-access"
)

// SessionModeAliases lists the IDs that providers give one of Kaji's generic modes, the best match first. Auto has those of the ask-before-acting modes it runs on; a provider's own mode has none.
func SessionModeAliases(mode string) []string {
	switch mode {
	case SessionModeFullAccess:
		return []string{"bypassPermissions", "yolo", SessionModeFullAccess, "allowAll", SessionModeAuto, "session"}
	case SessionModePlan:
		return []string{SessionModePlan, "read-only", "readonly", "denyUnmatched"}
	case SessionModeDefault:
		return []string{SessionModeDefault, "code", "session", "build", "onRequest"}
	case SessionModeAuto:
		return []string{SessionModeDefault, "code", "session", "build"}
	}
	return nil
}

// ResolveSessionMode returns the ID that mode has in a provider's mode list, or "" when the provider does not offer it.
func ResolveSessionMode(modes []SessionMode, mode string) string {
	if slices.ContainsFunc(modes, func(m SessionMode) bool { return m.ID == mode }) {
		return mode
	}
	find := func(ids []string) string {
		for _, id := range ids {
			if i := slices.IndexFunc(modes, func(m SessionMode) bool { return strings.EqualFold(m.ID, id) }); i >= 0 {
				return modes[i].ID
			}
		}
		return ""
	}
	aliases := SessionModeAliases(mode)
	if find(SessionModeAliases(SessionModeAuto)) != "" {
		// Beside an ask-before-acting mode, auto is Kaji's own reviewed mode and not the provider's.
		aliases = slices.DeleteFunc(aliases, func(id string) bool { return id == SessionModeAuto })
	}
	return find(aliases)
}

// MCPClientPreset is the access level offered when connecting an outside agent (T3 Code's read only, supervised and full access).
type MCPClientPreset string

const (
	MCPClientRead       MCPClientPreset = "read"
	MCPClientSupervised MCPClientPreset = "supervised"
	MCPClientFull       MCPClientPreset = "full"
)

// MCPClientPresets lists the presets in display order.
var MCPClientPresets = []MCPClientPreset{MCPClientRead, MCPClientSupervised, MCPClientFull}

const (
	// DefaultMCPClientDays is how long an outside agent's sign-in lasts unless the issuer picks another lifetime.
	DefaultMCPClientDays = 30
	// MaxMCPClientDays caps an outside agent's sign-in lifetime.
	MaxMCPClientDays = 365
)

// MCPClientPresetGrant expands a preset into its permissions and session mode ceiling. Read only can inspect; supervised can also start and message sessions that ask before risky tools; full access adds workspace management, automation and approval-skipping modes.
func MCPClientPresetGrant(p MCPClientPreset) ([]DaemonPermission, string, error) {
	switch p {
	case MCPClientRead:
		return []DaemonPermission{PermWorkspaceRead}, SessionModePlan, nil
	case MCPClientSupervised:
		return []DaemonPermission{PermWorkspaceRead, PermWorkspaceWrite}, SessionModeDefault, nil
	case MCPClientFull:
		return []DaemonPermission{PermWorkspaceRead, PermWorkspaceWrite, PermWorkspaceManage, PermAutomationManage}, SessionModeFullAccess, nil
	}
	return nil, "", fmt.Errorf("unknown MCP client preset %q (want read, supervised or full)", p)
}

// MCPClientPresetFor returns the preset matching a principal's permissions, or "" for a custom grant.
func MCPClientPresetFor(perms []DaemonPermission) MCPClientPreset {
	norm := NormalizePermissions(perms)
	for _, p := range MCPClientPresets {
		want, _, _ := MCPClientPresetGrant(p)
		if slices.Equal(norm, NormalizePermissions(want)) {
			return p
		}
	}
	return ""
}

// Expired reports whether the principal's sign-in lifetime has ended; principals without an expiry never expire.
func (p AccessPrincipal) Expired(now time.Time) bool {
	return p.ExpiresAt != nil && !now.Before(*p.ExpiresAt)
}

// SessionModeCeiling is the most permissive generic mode the principal may start or switch sessions into. Approval-skipping full access always requires workspace.manage; a principal without an explicit ceiling gets full access only with workspace.manage.
func (p AccessPrincipal) SessionModeCeiling() string {
	manage := slices.Contains(p.Permissions, PermWorkspaceManage)
	switch p.MaxSessionMode {
	case SessionModePlan:
		return SessionModePlan
	case SessionModeDefault:
		return SessionModeDefault
	}
	if manage {
		return SessionModeFullAccess
	}
	return SessionModeDefault
}

// sessionModeRank orders modes by authority: read-only planning, approval-asking default, then anything else (full access and provider modes such as bypassPermissions, yolo or acceptEdits), which is treated as approval-skipping.
func sessionModeRank(mode string) int {
	switch mode {
	case SessionModePlan, "read-only", "readonly":
		return 0
	case SessionModeDefault:
		return 1
	}
	return 2
}

// ClampSessionMode limits mode to ceiling. An empty mode (the provider or profile default, which may be full access) is pinned to the ceiling unless the ceiling is full access.
func ClampSessionMode(mode, ceiling string) string {
	if sessionModeRank(ceiling) >= 2 {
		return mode
	}
	if mode == "" || sessionModeRank(mode) > sessionModeRank(ceiling) {
		return ceiling
	}
	return mode
}

// CreateMCPClientRequest creates a principal and bearer credential for an outside MCP client.
type CreateMCPClientRequest struct {
	Name          string          `json:"name"`
	Preset        MCPClientPreset `json:"preset,omitempty"`
	ExpiresInDays int             `json:"expiresInDays,omitempty"`
}

// MCP endpoint URL sources: the daemon's own listen address, or a running tunnel that forwards to it.
const (
	MCPURLSourceListen = "listen"
	MCPURLSourceTunnel = "tunnel"
)

// MCPClientCommands are ready-to-paste setup lines for common MCP clients.
type MCPClientCommands struct {
	Claude  string `json:"claude"`
	Codex   string `json:"codex"`
	Generic string `json:"generic"`
}

// CreateMCPClientResponse carries the one-time bearer token and the setup commands that embed it. The token is never shown again.
type CreateMCPClientResponse struct {
	PrincipalID string            `json:"principalId"`
	Principal   AccessPrincipal   `json:"principal"`
	Token       string            `json:"token"`
	URL         string            `json:"url"`
	URLSource   string            `json:"urlSource"`
	Insecure    bool              `json:"insecure,omitempty"` // plain http on a non-loopback address
	Commands    MCPClientCommands `json:"commands"`
}

// MCPServerName is the server name outside clients register Kaji under.
const MCPServerName = "kaji"

// MCPTokenEnvVar holds the bearer token for clients that read it from the environment (Codex CLI's --bearer-token-env-var).
const MCPTokenEnvVar = "KAJI_MCP_TOKEN"

// BuildMCPClientCommands renders the Claude Code and Codex CLI setup lines and a generic mcpServers JSON entry for an endpoint and bearer token.
func BuildMCPClientCommands(url, token string) MCPClientCommands {
	generic, _ := json.MarshalIndent(map[string]any{
		"mcpServers": map[string]any{
			MCPServerName: map[string]any{
				"type":    "http",
				"url":     url,
				"headers": map[string]string{"Authorization": "Bearer " + token},
			},
		},
	}, "", "  ")
	cmds := MCPClientCommands{Generic: string(generic)}
	qURL, errURL := syntax.Quote(url, syntax.LangPOSIX)
	qHeader, errHeader := syntax.Quote("Authorization: Bearer "+token, syntax.LangPOSIX)
	qToken, errToken := syntax.Quote(token, syntax.LangPOSIX)
	// A value no POSIX shell word can carry (control characters) gets no shell line; the generic JSON entry still works.
	if errURL == nil && errHeader == nil && errToken == nil {
		cmds.Claude = fmt.Sprintf("claude mcp add --transport http %s %s --header %s", MCPServerName, qURL, qHeader)
		cmds.Codex = fmt.Sprintf("export %s=%s && codex mcp add %s --url %s --bearer-token-env-var %s", MCPTokenEnvVar, qToken, MCPServerName, qURL, MCPTokenEnvVar)
	}
	return cmds
}
