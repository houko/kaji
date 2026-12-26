package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Keep selected output stable while a tool appends text or replaces its tail. While running, a log shows its last line until the reader scrolls up, and again once they are back at the end; one opened later starts at its first line. A nil running is a text that is complete.
func SelectableToolLog(cx *core.Scope, app *state.AppState, output func() string, running func() bool, conv *chat.ConversationState) core.Node {
	colors := ui.ColorsOf(cx)
	held := core.NewSignal(cx, "")
	scroll := &core.Ref{}
	following, lastY := false, core.Points(0)
	if running != nil {
		runs := core.NewMemo(cx, running)
		cx.Effect(func() { following = runs.Get() || following })
	}
	return core.View{Children: []core.Node{
		core.Scroll{Ref: scroll, TestID: "tool-log", Style: core.Style{MaxHeight: core.Pt(260)}, OnScroll: func(e core.ScrollEvent) {
			switch {
			case e.Offset.Y+e.Size.Height >= e.ContentSize.Height-2:
				following = true
			case e.Offset.Y >= lastY-1 && e.Offset.Y <= lastY:
				// A trackpad moved slowly scrolls in steps of less than a point, which add up from where they began.
				return
			case e.Offset.Y < lastY:
				following = false
			}
			lastY = e.Offset.Y
		}, Children: []core.Node{
			core.View{Selectable: true, OnLayout: func(core.Bounds) {
				if following && held.GetUntracked() == "" {
					scroll.ScrollToEnd(false)
				}
			}, OnMouseDown: func(core.MouseButtonEvent) {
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
				}, Style: core.Style{FontFamily: app.CodeFamily(), FontSize: 11.5}, StyleFunc: theme.Colored(colors.Text)},
			}},
		}},
		core.Show{When: func() bool { return held.Get() != "" && held.Get() != output() }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "tool-new-output", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.ToolUpdated(cx) }, OnPress: func() { held.Set("") }}
		}},
	}}
}
