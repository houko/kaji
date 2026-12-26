package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

// phoneLine is line on a phone.
func improvementLine(p workspace.PromptImprovement, cx *core.Scope) core.Node {
	return core.Show{When: p.Shows, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		return core.View{TestID: "prompt-improvement", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(0, 12)}, Children: []core.Node{
			core.Show{When: p.Running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Muted} }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.WandSparkles, 15, colors.Muted) }},
			core.View{Style: phone.Grow, Children: []core.Node{phone.Label(func() string { return p.State(cx) }, phone.TypeMeta, colors.Muted, 1)}},
			phone.TextAction(cx, "prompt-improvement-back", func() string { return p.Back(cx) }, func() { p.App.Improver.Leave(p.Pane) }),
		}}
	}}
}
