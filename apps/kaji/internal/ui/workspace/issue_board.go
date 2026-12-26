package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// issueBoardAction puts an issue on the project's board, and opens the board for one that is there.
func issueBoardAction(cx *core.Scope, app *state.AppState, issue protocol.ForgeIssue) core.Node {
	id := NonEmptyIssueID(issue)
	return core.Show{When: app.Boards.TakesIssues, Then: func(cx *core.Scope) core.Node {
		return core.Show{
			When: func() bool { _, ok := app.Boards.IssueCard(issue); return ok },
			Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "btn-issue-on-board-" + id, TextFunc: func() string { return locales.GitIssueOnBoard(cx) }, Icon: lucide.Check, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { ShowIssueCard(cx, app, issue) }}
			},
			Else: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "btn-issue-to-board-" + id, TextFunc: func() string { return locales.GitIssueToBoard(cx) }, Icon: lucide.SquareKanban, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { app.Boards.AddIssue(issue) }}
			},
		}
	}}
}

// ShowIssueCard opens the board an issue is on.
func ShowIssueCard(cx *core.Scope, app *state.AppState, issue protocol.ForgeIssue) {
	var card protocol.BoardCard
	var ok bool
	cx.Untrack(func() { card, ok = app.Boards.IssueCard(issue) })
	if ok {
		app.Boards.Show(card)
	}
}
