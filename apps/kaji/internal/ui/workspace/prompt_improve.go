package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// promptImprovement is what stands over the composer in pane while the model writes its draft anew, and with the new wording until the user changes it.
type promptImprovement struct {
	app  *state.AppState
	pane string
}

func (p promptImprovement) running() bool {
	return p.app.Improver.State(p.pane) == state.PromptImproving
}

func (p promptImprovement) shows() bool {
	return p.app.Improver.State(p.pane) != state.PromptAsWritten
}

func (p promptImprovement) state(cx *core.Scope) string {
	if p.running() {
		return locales.ImprovePromptRunning(cx)
	}
	return locales.ImprovePromptDone(cx)
}

func (p promptImprovement) back(cx *core.Scope) string {
	if p.running() {
		return locales.ImprovePromptStop(cx)
	}
	return locales.ImprovePromptUndo(cx)
}

func (p promptImprovement) line(cx *core.Scope) core.Node {
	return core.Show{When: p.shows, Then: func(cx *core.Scope) core.Node {
		muted := ui.ColorsOf(cx).Muted
		return core.View{TestID: "prompt-improvement", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 4, Right: 4, Bottom: 4, Left: 10}}, Children: []core.Node{
			core.Show{When: p.running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 13, LineWidth: 2, Tint: muted} }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.WandSparkles, 13, muted) }},
			core.Text{ContentFunc: func() string { return p.state(cx) }, Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(muted)},
			motion.Action{TestID: "prompt-improvement-back", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return p.back(cx) }, OnPress: func() { p.app.Improver.Leave(p.pane) }},
		}}
	}}
}

// phoneLine is line on a phone.
func (p promptImprovement) phoneLine(cx *core.Scope) core.Node {
	return core.Show{When: p.shows, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		return core.View{TestID: "prompt-improvement", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(0, 12)}, Children: []core.Node{
			core.Show{When: p.running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Muted} }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.WandSparkles, 15, colors.Muted) }},
			core.View{Style: phone.Grow, Children: []core.Node{phone.Label(func() string { return p.state(cx) }, phone.TypeMeta, colors.Muted, 1)}},
			phone.TextAction(cx, "prompt-improvement-back", func() string { return p.back(cx) }, func() { p.app.Improver.Leave(p.pane) }),
		}}
	}}
}
