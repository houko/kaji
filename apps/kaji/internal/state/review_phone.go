package state

import "github.com/nsgo-dev/nsgo/core"

// Unsent are the open notes no agent has got yet, which a phone offers to send in one tap. The pull request's threads go one by one, each when the user picks it (tracked).
func (r *ReviewNotesState) Unsent() []ReviewComment {
	var out []ReviewComment
	for _, c := range r.Comments() {
		if c.Note != nil && !c.Resolved() && c.Note.SentAt.IsZero() {
			out = append(out, c)
		}
	}
	return out
}

// SendUnsent sends them as one prompt to agentID, a new agent when "", and opens its conversation.
func (r *ReviewNotesState) SendUnsent(agentID string) bool {
	if r.app.SelectedWorkspaceID.GetUntracked() == "" {
		return false
	}
	return r.send(agentID, core.Untracked(r.app.Scope, r.Unsent))
}
