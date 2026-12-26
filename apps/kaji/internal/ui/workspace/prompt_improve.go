package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PromptImprovement is what stands over the composer in pane while the model writes its draft anew, and with the new wording until the user changes it.
type PromptImprovement struct {
	App  *state.AppState
	Pane string
}

func (p PromptImprovement) Running() bool {
	return p.App.Improver.State(p.Pane) == state.PromptImproving
}

func (p PromptImprovement) Shows() bool {
	return p.App.Improver.State(p.Pane) != state.PromptAsWritten
}

func (p PromptImprovement) State(cx *core.Scope) string {
	if p.Running() {
		return locales.ImprovePromptRunning(cx)
	}
	return locales.ImprovePromptDone(cx)
}

func (p PromptImprovement) Back(cx *core.Scope) string {
	if p.Running() {
		return locales.ImprovePromptStop(cx)
	}
	return locales.ImprovePromptUndo(cx)
}

func (p PromptImprovement) line(cx *core.Scope) core.Node {
	return core.Show{When: p.Shows, Then: func(cx *core.Scope) core.Node {
		muted := ui.ColorsOf(cx).Muted
		return core.View{TestID: "prompt-improvement", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 4, Right: 4, Bottom: 4, Left: 10}}, Children: []core.Node{
			core.Show{When: p.Running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 13, LineWidth: 2, Tint: muted} }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.WandSparkles, 13, muted) }},
			core.Text{ContentFunc: func() string { return p.State(cx) }, Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(muted)},
			motion.Action{TestID: "prompt-improvement-back", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return p.Back(cx) }, OnPress: func() { p.App.Improver.Leave(p.Pane) }},
		}}
	}}
}
