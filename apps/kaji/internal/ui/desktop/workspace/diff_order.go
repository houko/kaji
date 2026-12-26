package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffOrderSelect switches the stack between the file tree's order and the importance order (Amp's smart diff file ordering).
func diffOrderSelect(cx *core.Scope, app *state.AppState) core.Node {
	return motion.Select[string]{
		TestID:    "diff-order-select",
		Style:     core.Style{Width: core.Pt(170), Height: core.Pt(28), FontSize: 12},
		LabelFunc: func() string { return locales.DiffFileOrder(cx) },
		Value:     app.DiffReview.Order.Get,
		OnChange: func(v string) {
			_ = app.DiffReview.Order.Set(v)
			// Choosing the importance order is the reader's own reorder, so the latest ranking of the scope shows at once.
			if v == state.DiffOrderImportance {
				app.DiffReview.ApplyPending()
			}
		},
		OptionsFunc: func() []ui.Option[string] {
			return []ui.Option[string]{
				{Value: state.DiffOrderTree, Label: locales.DiffOrderTree(cx), TestID: "diff-order-" + state.DiffOrderTree},
				{Value: state.DiffOrderImportance, Label: locales.DiffOrderImportance(cx), TestID: "diff-order-" + state.DiffOrderImportance},
			}
		},
	}
}

// diffApplyOrderButton offers a ranking that orders the shown diff differently from the stack, so files never move while being read; applying it scrolls back to the first file.
func diffApplyOrderButton(cx *core.Scope, app *state.AppState, files func() []protocol.CheckoutDiffFile, hooks workspace.DiffStackHooks) core.Node {
	return core.Show{
		When: func() bool {
			return app.DiffReview.Order.Get() == state.DiffOrderImportance && app.DiffReview.PendingOrder(files()) != nil
		},
		Then: func(cx *core.Scope) core.Node {
			return motion.Action{
				TestID:   "diff-apply-order",
				TextFunc: func() string { return locales.DiffApplyFileOrder(cx) },
				Icon:     lucide.ListOrdered,
				Variant:  ui.ButtonSecondary,
				Size:     ui.SizeSmall,
				OnPress: func() {
					app.DiffReview.ApplyPending()
					hooks.ScrollTop()
				},
			}
		},
	}
}
