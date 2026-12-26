package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffScopeTurnPrefix starts a scope picker value that selects a turn; the prefix alone is the latest turn.
const diffScopeTurnPrefix = "turn:"

// diffScopeSelect picks what the Review pane compares, remembered per workspace: the branch against its base with uncommitted edits (the default), the latest session turn or one earlier turn, the uncommitted changes, the index, or the branch's commits (t3code's DiffPanel scope picker).
func diffScopeSelect(cx *core.Scope, app *state.AppState, refresh func()) core.Node {
	return motion.Select[string]{
		TestID: "diff-mode-select",
		Style:  core.Style{Width: core.Pt(220), Height: core.Pt(28), FontSize: 12},
		Value: func() string {
			if mode := app.DiffMode.Get(); mode != protocol.DiffModeTurn {
				return string(mode)
			}
			return diffScopeTurnPrefix + app.DiffReview.TurnID.Get()
		},
		OnChange: func(v string) {
			if id, ok := strings.CutPrefix(v, diffScopeTurnPrefix); ok {
				app.DiffReview.ChooseMode(protocol.DiffModeTurn, id)
			} else {
				app.DiffReview.ChooseMode(protocol.CheckoutDiffMode(v), "")
			}
			refresh()
		},
		OptionsFunc: func() []ui.Option[string] {
			opts := []ui.Option[string]{
				{Value: string(protocol.DiffModeAll), Label: locales.DiffAllChanges(cx), TestID: "diff-scope-" + string(protocol.DiffModeAll)},
				{Value: diffScopeTurnPrefix, Label: locales.DiffLatestTurn(cx), TestID: "diff-scope-latest-turn"},
				{Value: string(protocol.DiffModeWorkingTree), Label: locales.DiffWorkingTree(cx), TestID: "diff-scope-" + string(protocol.DiffModeWorkingTree)},
				{Value: string(protocol.DiffModeStaged), Label: locales.DiffStaged(cx), TestID: "diff-scope-" + string(protocol.DiffModeStaged)},
				{Value: string(protocol.DiffModeBranchBase), Label: locales.DiffBranchBase(cx), TestID: "diff-scope-" + string(protocol.DiffModeBranchBase)},
			}
			colors := ui.ColorsOf(cx)
			for _, t := range app.DiffReview.Turns.Get() {
				prompt := workspace.ClipEllipsis(t.Prompt, 40)
				opts = append(opts, ui.Option[string]{
					Value:    diffScopeTurnPrefix + t.TurnID,
					Label:    locales.DiffTurnOption(cx, strconv.Itoa(t.Number), prompt),
					Group:    locales.DiffTurnsGroup(cx),
					TestID:   "diff-scope-turn-" + t.TurnID,
					Trailing: theme.Text(workspace.TurnStatLabel(cx, t), 11, ui.Regular, colors.Muted),
				})
			}
			return opts
		},
	}
}

// diffSharedWorktreeHint warns that a turn diff includes other sessions' edits, when another session ran in the same checkout during the turn.
func diffSharedWorktreeHint(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return workspace.DiffSharesWorktree(app) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "diff-shared-worktree",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.Users, 13, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					theme.Textf(func() string { return locales.DiffSharedWorktree(cx) }, 12, ui.Regular, colors.Muted),
				},
			}
		},
	}
}

// diffEmptyState explains why the pane shows no file: they are still being read or could not be, a turn checkpoint the repository no longer holds, no turn to show, only test files changed while they are hidden, or no changes at all.
func diffEmptyState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	problem := func() bool { return workspace.DiffEmptyProblem(app) }
	return core.Show{
		When: func() bool { return app.DiffReview.Loading.Get() && !problem() },
		Then: func(cx *core.Scope) core.Node {
			return workspace.PaneLoading("diff-loading", colors.Muted, func() string { return workspace.DiffEmptyText(cx, app) })
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "diff-empty",
				Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(16)},
				Children: []core.Node{
					core.Show{When: func() bool { return !problem() }, Then: func(*core.Scope) core.Node { return motion.Dial(cx, "pane-diff") }},
					theme.IconOf(func() *core.SVG {
						if problem() {
							return lucide.TriangleAlert()
						}
						return lucide.CircleCheck()
					}, 24, func() core.Color {
						if problem() {
							return theme.StatusWarning(cx.Dark())
						}
						return theme.StatusSuccess(cx.Dark())
					}),
					theme.Textf(func() string { return workspace.DiffEmptyText(cx, app) }, 14, ui.Medium, colors.Text),
					core.Show{When: func() bool { return workspace.DiffRetryable(app) }, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "diff-retry", TextFunc: func() string { return locales.GitReadRetry(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.DiffReview.Retry}
					}},
				},
			}
		},
	}
}
