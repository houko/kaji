package protocol

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Workspace status comment and lineage (Orca worktree checkpoints, parent workspaces and provenance): a session or the user keeps a short live status note on a workspace, a workspace can nest under a parent of the same project, and every workspace records who created it.
const (
	MsgWorkspaceStatusSetReq  = "workspace.status.set.request"
	MsgWorkspaceStatusSetResp = "workspace.status.set.response"
)

// MaxWorkspaceCommentRunes bounds a workspace status comment; it is a one-glance checkpoint, not a log.
const MaxWorkspaceCommentRunes = 1000

// WorkspaceStatusRequest patches a workspace's status comment and Kanban board column; a nil field is left unchanged and an empty Comment clears it.
type WorkspaceStatusRequest struct {
	WorkspaceID string                `json:"workspaceId"`
	Comment     *string               `json:"comment,omitempty"`
	BoardStatus *WorkspaceBoardStatus `json:"boardStatus,omitempty"`
}

// NormalizeWorkspaceComment trims a status comment and rejects one longer than MaxWorkspaceCommentRunes.
func NormalizeWorkspaceComment(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxWorkspaceCommentRunes {
		return "", errors.New("comment exceeds 1000 characters")
	}
	return s, nil
}

// ValidBoardStatus reports whether st names one of the Kanban board columns.
func ValidBoardStatus(st WorkspaceBoardStatus) bool {
	switch st {
	case BoardTodo, BoardInProgress, BoardInReview, BoardDone:
		return true
	}
	return false
}

// WorkspaceProvenance says how a workspace came to exist. The daemon records the creating surface in Workspace.CreatedBy (user, cli, mcp_session or other_client); arena and schedule are derived from ArenaGroupID and the kaji.schedule-run label of the workspace's sessions (see Workspace.Provenance).
type WorkspaceProvenance string

const (
	// ProvenanceUser is a workspace created in the Kaji app on a desktop.
	ProvenanceUser WorkspaceProvenance = "user"
	// ProvenanceCLI is a workspace created with the kaji command line.
	ProvenanceCLI WorkspaceProvenance = "cli"
	// ProvenanceMCPSession is a workspace created by a session through Kaji's MCP tools, a Kaji session (CreatorSessionID) or an outside MCP client.
	ProvenanceMCPSession WorkspaceProvenance = "mcp_session"
	// ProvenanceOtherClient is a workspace created from another paired client: the mobile app or a browser.
	ProvenanceOtherClient WorkspaceProvenance = "other_client"
	// ProvenanceArena is a workspace launched as one lane of an arena run.
	ProvenanceArena WorkspaceProvenance = "arena"
	// ProvenanceSchedule is a per-run workspace a schedule created.
	ProvenanceSchedule WorkspaceProvenance = "schedule"
)

// WorkspaceCreatorFor maps the connecting client's type and reported platform to the surface recorded in Workspace.CreatedBy. The Kaji app identifies as a desktop client on every platform, so its mobile and web builds are told apart by platform.
func WorkspaceCreatorFor(clientType ClientType, platform string) WorkspaceProvenance {
	switch clientType {
	case ClientCLI:
		return ProvenanceCLI
	case ClientMCP:
		return ProvenanceMCPSession
	case ClientMobile, ClientBrowser:
		return ProvenanceOtherClient
	}
	switch strings.ToLower(platform) {
	case "ios", "android", "js", "web":
		return ProvenanceOtherClient
	}
	return ProvenanceUser
}

// Provenance resolves how the workspace came to exist: an arena lane by its ArenaGroupID, a schedule's per-run workspace when the daemon created it and every one of its sessions carries the kaji.schedule-run label, otherwise the recorded CreatedBy. Workspaces recorded before provenance existed read as user.
func (w Workspace) Provenance(sessions []SessionSnapshot) WorkspaceProvenance {
	if w.ArenaGroupID != "" {
		return ProvenanceArena
	}
	if w.CreatedBy != "" {
		return w.CreatedBy
	}
	scheduled := false
	for _, a := range sessions {
		if a.WorkspaceID != w.ID {
			continue
		}
		if a.Labels[LabelScheduleRun] == "" {
			return ProvenanceUser
		}
		scheduled = true
	}
	if scheduled {
		return ProvenanceSchedule
	}
	return ProvenanceUser
}
