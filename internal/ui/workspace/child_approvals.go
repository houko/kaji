package workspace

import (
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/protocol"
)

// pendingApproval is a permission request waiting on the selected agent or on one of its child agents or side chats, at any depth; FromTitle names the asking child ("" for the selected agent itself), so the parent can unblock a delegated tree without opening each child (t3code's ChildThreadApprovals).
type pendingApproval struct {
	protocol.AgentPermissionRequest
	AgentID   string
	FromTitle string
}

// pendingApprovals lists the permission requests of the agent a chat shows, then its children's, depth first, tracked.
func pendingApprovals(app *state.AppState, agentID func() string) []pendingApproval {
	ag := app.Agent(agentID())
	if ag == nil {
		return nil
	}
	var out []pendingApproval
	for _, p := range ag.PendingPermissions {
		out = append(out, pendingApproval{AgentPermissionRequest: p, AgentID: ag.ID})
	}
	seen := map[string]bool{ag.ID: true}
	var visit func(parentID string)
	visit = func(parentID string) {
		for _, child := range append(childAgents(app, parentID), app.SideChatsOf(parentID)...) {
			if seen[child.ID] {
				continue
			}
			seen[child.ID] = true
			title := nonEmpty(child.Title, child.ID)
			for _, p := range child.PendingPermissions {
				out = append(out, pendingApproval{AgentPermissionRequest: p, AgentID: child.ID, FromTitle: title})
			}
			visit(child.ID)
		}
	}
	visit(ag.ID)
	return out
}
