package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShowIssueCard opens the board an issue is on.
func ShowIssueCard(cx *core.Scope, app *state.AppState, issue protocol.ForgeIssue) {
	var card protocol.BoardCard
	var ok bool
	cx.Untrack(func() { card, ok = app.Boards.IssueCard(issue) })
	if ok {
		app.Boards.Show(card)
	}
}
