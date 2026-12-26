package protocol

import "strings"

const (
	MsgWorkspaceFoldersSetReq  = "workspace.folders.set.request"
	MsgWorkspaceFoldersSetResp = "workspace.folders.set.response"
)

// MaxWorkspaceFolders is how many further folders a workspace may have.
const MaxWorkspaceFolders = 16

// WorkspaceFoldersRequest replaces Workspace.ExtraDirs. The daemon answers with the saved workspace.
type WorkspaceFoldersRequest struct {
	WorkspaceID string   `json:"workspaceId"`
	Folders     []string `json:"folders"`
}

// WorkspaceFoldersPrompt tells a session which folders its workspace has beside its own, "" for none.
func WorkspaceFoldersPrompt(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}
	return "This workspace spans further folders beside the working directory. What is in them belongs to the work as well; name it by its absolute path:\n- " + strings.Join(dirs, "\n- ")
}
