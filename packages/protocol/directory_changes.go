package protocol

// Cursor-based incremental sync of the daemon directory (Paseo directory-sync): a reconnecting client sends the cursor from its last sync and receives only what changed since, or a full snapshot when the cursor is missing, from another daemon run, or expired.
const (
	MsgDirectoryChangesReq  = "directory.changes.request"
	MsgDirectoryChangesResp = "directory.changes.response"
)

// DirectoryCursor marks how far a client has applied the directory. Epoch changes whenever the daemon restarts, invalidating every older cursor.
type DirectoryCursor struct {
	Epoch string `json:"epoch"`
	Seq   int64  `json:"seq"`
}

type DirectoryChangesRequest struct {
	Cursor *DirectoryCursor `json:"cursor,omitempty"`
}

// Directory sync modes and snapshot reasons.
const (
	DirectoryModeChanges  = "changes"
	DirectoryModeSnapshot = "snapshot"

	DirectorySnapshotNoCursor      = "no_cursor"
	DirectorySnapshotEpochChanged  = "epoch_changed"
	DirectorySnapshotCursorExpired = "cursor_expired"
)

// DirectoryChangesResponse carries upserts and removals after the cursor (mode "changes"), or every current value (mode "snapshot", where removals are empty and the client replaces its copy). Workspaces include archived ones and carry no CheckoutStatus; sessions exclude archived ones.
type DirectoryChangesResponse struct {
	Mode              string            `json:"mode"`
	Reason            string            `json:"reason,omitempty"`
	Cursor            DirectoryCursor   `json:"cursor"`
	Projects          []Project         `json:"projects"`
	Workspaces        []Workspace       `json:"workspaces"`
	Sessions          []SessionSnapshot `json:"sessions"`
	RemovedProjects   []string          `json:"removedProjects,omitempty"`
	RemovedWorkspaces []string          `json:"removedWorkspaces,omitempty"`
	RemovedSessions   []string          `json:"removedSessions,omitempty"`
}
