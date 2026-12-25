package protocol

import (
	"path/filepath"
	"strings"
)

// TitleSource records who set a session's or workspace's title: TitleSourceAuto for titles Kaji derived or generated, which generation may replace, and TitleSourceUser for titles the user, a session or a client chose, which are never replaced without an explicit force.
type TitleSource string

const (
	TitleSourceAuto TitleSource = "auto"
	TitleSourceUser TitleSource = "user"
)

// Session and workspace title regeneration (Alma thread titles): the metadata model rewrites the title from the session's first prompt and reply, or the workspace's first prompt. A user-set title is replaced only with Force, which hands the title back to Kaji.
const (
	MsgSessionTitleRegenerateReq    = "session.title.regenerate.request"
	MsgSessionTitleRegenerateResp   = "session.title.regenerate.response"
	MsgWorkspaceTitleRegenerateReq  = "workspace.title.regenerate.request"
	MsgWorkspaceTitleRegenerateResp = "workspace.title.regenerate.response"
)

// SessionTitleRegenerateRequest regenerates a session's title; the response is the updated SessionSnapshot.
type SessionTitleRegenerateRequest struct {
	SessionID string `json:"sessionId"`
	// Force replaces a user-set title too.
	Force bool `json:"force,omitempty"`
}

// WorkspaceTitleRegenerateRequest regenerates a workspace's title without renaming its branch; the response is the updated Workspace.
type WorkspaceTitleRegenerateRequest struct {
	WorkspaceID string `json:"workspaceId"`
	// Force replaces a user-set title too.
	Force bool `json:"force,omitempty"`
}

// DefaultSessionTitle names a session that has no prompt yet.
const DefaultSessionTitle = "New session"

// IsDefaultSessionTitle reports whether title is the placeholder of a session without a prompt.
func IsDefaultSessionTitle(title string) bool {
	return strings.EqualFold(strings.TrimSpace(title), DefaultSessionTitle)
}

// maxDerivedTitleRunes bounds a title cut from a prompt.
const maxDerivedTitleRunes = 48

// DeriveSessionTitle is the title Kaji gives a session before any generation: the first line of its first prompt, cut to 48 characters, or DefaultSessionTitle when the prompt is blank.
func DeriveSessionTitle(prompt string) string {
	p := strings.TrimSpace(prompt)
	if p == "" {
		return DefaultSessionTitle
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

// UserTitled reports whether the session's title was chosen by the user rather than derived or generated.
func (a SessionSnapshot) UserTitled() bool { return a.TitleSource == TitleSourceUser }

// UserTitled reports whether the workspace's title was chosen by the user rather than derived or generated.
func (w Workspace) UserTitled() bool { return w.TitleSource == TitleSourceUser }
