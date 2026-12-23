package modals

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// keptBranchesDialog reviews the branches a workspace cleanup kept because `git branch -d` found them unmerged, and force-deletes the ones picked (Orca "Review N branches").
func keptBranchesDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	cl := app.Cleanup
	closeDialog := func() {
		cl.KeptBranchesOpen.Set(false)
		cl.BranchPicks.Set(nil)
	}
	return motion.Dialog{
		TestID:          "cleanup-kept-branches-dialog",
		Open:            cl.KeptBranchesOpen.Get,
		TitleFunc:       func() string { return locales.CleanupKeptBranchesTitle(cx) },
		DescriptionFunc: func() string { return locales.CleanupKeptBranchesDesc(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 8, MinWidth: core.Pt(380)},
				Children: []core.Node{
					core.Each(cl.KeptBranches.Get, func(r protocol.WorkspaceCleanupRunRow) string { return r.WorkspaceID },
						func(cx *core.Scope, item func() protocol.WorkspaceCleanupRunRow, _ func() int) core.Node {
							id := item().WorkspaceID
							return core.View{
								TestID: "cleanup-kept-branch-" + id,
								Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8},
								Children: []core.Node{
									motion.Checkbox{
										TestID:    "cleanup-kept-branch-pick-" + id,
										LabelFunc: func() string { return item().BranchKept },
										Checked:   func() bool { return slices.Contains(cl.BranchPicks.Get(), item().WorkspaceID) },
										OnChange:  func(on bool) { cl.ToggleBranchPick(item().WorkspaceID, on) },
									},
									core.View{
										Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
										Children: []core.Node{
											theme.Textf(func() string { return item().BranchKept }, 13, ui.Medium, colors.Text),
											core.Text{
												ContentFunc: func() string { return item().Title },
												MaxLines:    1,
												Style:       core.Style{FontSize: 11.5},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
										},
									},
								},
							}
						}),
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Margin: core.Edges{Top: 6}},
						Children: []core.Node{
							motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: closeDialog},
							motion.Action{
								TestID:   "cleanup-kept-branches-delete",
								TextFunc: func() string { return locales.CleanupDeleteBranches(cx, len(cl.BranchPicks.Get())) },
								Variant:  ui.ButtonDanger,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return len(cl.BranchPicks.Get()) == 0 },
								OnPress:  cl.ForceDeletePickedBranches,
							},
						},
					},
				},
			},
		},
	}
}
