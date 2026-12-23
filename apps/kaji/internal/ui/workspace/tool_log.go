package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Keep selected output stable while a tool appends text or replaces its tail.
func selectableToolLog(cx *core.Scope, output func() string, conv *chat.ConversationState) core.Node {
	colors := ui.ColorsOf(cx)
	held := core.NewSignal(cx, "")
	return core.View{Children: []core.Node{
		core.Scroll{Style: core.Style{MaxHeight: core.Pt(260)}, Children: []core.Node{
			core.View{Selectable: true, OnMouseDown: func(core.MouseButtonEvent) {
				if conv != nil {
					conv.StopFollowing()
				}
				if held.GetUntracked() == "" {
					held.Set(output())
				}
			}, Children: []core.Node{
				core.Text{ContentFunc: func() string {
					if v := held.Get(); v != "" {
						return v
					}
					return output()
				}, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}, StyleFunc: theme.Colored(colors.Text)},
			}},
		}},
		core.Show{When: func() bool { return held.Get() != "" && held.Get() != output() }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "tool-new-output", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.ToolUpdated(cx) }, OnPress: func() { held.Set("") }}
		}},
	}}
}
