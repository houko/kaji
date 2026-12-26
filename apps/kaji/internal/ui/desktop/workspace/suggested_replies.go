package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// suggestedReplies are the replies the last turn suggests, in a row over the empty message box. Tab in the box takes the first one.
func suggestedReplies(cx *core.Scope, app *state.AppState, focused func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	list := core.NewMemoFunc(cx, app.SuggestedReplies.List, nil).Get
	return core.Show{When: func() bool { return len(list()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{
			TestID:    "suggested-replies",
			LabelFunc: func() string { return locales.SuggestedReplies(cx) },
			Style:     core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Bottom: 6}},
			Children: []core.Node{
				core.Show{When: focused, Then: func(cx *core.Scope) core.Node {
					cx.OnKeyWith("tab", core.KeyOptions{When: core.KeyAlways}, func() {
						if all := core.Untracked(cx, list); len(all) > 0 {
							app.SuggestedReplies.Take(all[0])
						}
					})
					return core.View{}
				}},
				core.Each(list, func(reply string) string { return reply }, func(cx *core.Scope, item func() string, index func() int) core.Node {
					return base.Button{
						TestID:    "suggested-reply",
						LabelFunc: item,
						OnPress:   func(core.PressEvent) { app.SuggestedReplies.Take(item()) },
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MaxWidth: core.Pct(100), Height: core.Pt(28), Padding: core.Symmetric(0, 10), CornerRadius: 8, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface(), BorderColor: colors.Border(), Hover: &core.Style{Background: colors.Raised()}, FocusVisible: ui.FocusRing(-2)}
						},
						Children: []core.Node{
							core.Text{ContentFunc: item, MaxLines: 1, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
							core.Show{When: func() bool { return index() == 0 && focused() }, Then: func(cx *core.Scope) core.Node {
								return theme.Text(cx.KeyLabel("tab"), 11, ui.Regular, colors.Faint)
							}},
						},
					}
				}),
			},
		}
	}}
}
