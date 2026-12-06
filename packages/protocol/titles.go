package protocol

import (
	"path/filepath"
	"strings"
)

// TitleSource records who set an agent's or workspace's title: TitleSourceAuto for titles Kaji derived or generated, which generation may replace, and TitleSourceUser for titles the user, an agent or a client chose, which are never replaced without an explicit force.
type TitleSource string

const (
	TitleSourceAuto TitleSource = "auto"
	TitleSourceUser TitleSource = "user"
)

// Agent and workspace title regeneration (Alma thread titles): the metadata model rewrites the title from the agent's first prompt and reply, or the workspace's first prompt. A user-set title is replaced only with Force, which hands the title back to Kaji.
const (
	MsgAgentTitleRegenerateReq      = "agent.title.regenerate.request"
	MsgAgentTitleRegenerateResp     = "agent.title.regenerate.response"
	MsgWorkspaceTitleRegenerateReq  = "workspace.title.regenerate.request"
	MsgWorkspaceTitleRegenerateResp = "workspace.title.regenerate.response"
)

// AgentTitleRegenerateRequest regenerates an agent's title; the response is the updated AgentSnapshot.
type AgentTitleRegenerateRequest struct {
	AgentID string `json:"agentId"`
	// Force replaces a user-set title too.
	Force bool `json:"force,omitempty"`
}

// WorkspaceTitleRegenerateRequest regenerates a workspace's title without renaming its branch; the response is the updated Workspace.
type WorkspaceTitleRegenerateRequest struct {
	WorkspaceID string `json:"workspaceId"`
	// Force replaces a user-set title too.
	Force bool `json:"force,omitempty"`
}

// DefaultAgentTitle names an agent that has no prompt yet.
const DefaultAgentTitle = "New agent"

// maxDerivedTitleRunes bounds a title cut from a prompt.
const maxDerivedTitleRunes = 48

// DeriveAgentTitle is the title Kaji gives an agent before any generation: the first line of its first prompt, cut to 48 characters, or DefaultAgentTitle when the prompt is blank.
func DeriveAgentTitle(prompt string) string {
	p := strings.TrimSpace(prompt)
	if p == "" {
		return DefaultAgentTitle
	}
	if nl := strings.IndexByte(p, '\n'); nl >= 0 {
		p = p[:nl]
	}
	runes := []rune(p)
	if len(runes) > maxDerivedTitleRunes {
		return string(runes[:maxDerivedTitleRunes]) + "…"
	}
	return p
}

// WorkspacePlaceholderTitle is the title a workspace gets when none is given: its branch, else its directory name.
func WorkspacePlaceholderTitle(branch, cwd string) string {
	if branch != "" {
		return branch
	}
	return filepath.Base(cwd)
}

// UserTitled reports whether the agent's title was chosen by the user rather than derived or generated.
func (a AgentSnapshot) UserTitled() bool { return a.TitleSource == TitleSourceUser }

// UserTitled reports whether the workspace's title was chosen by the user rather than derived or generated.
func (w Workspace) UserTitled() bool { return w.TitleSource == TitleSourceUser }
