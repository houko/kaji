package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// timelinePromptsSubmenu lists the chat's human prompts in the chat header's ⋯, which loads them as it opens; choosing one loads history back to it and scrolls there.
func timelinePromptsSubmenu(cx *core.Scope, app *state.AppState, sessionID func() string, view func() *state.TimelineView) core.Node {
	prompts := func() []protocol.TimelinePrompt {
		if v := view(); v != nil {
			return v.Prompts.Get()
		}
		return nil
	}
	return motion.Submenu{
		TestID: "chat-more-timeline",
		Text:   locales.TimelineJumpToPrompt(cx),
		Icon:   lucide.ListOrdered,
		Back:   locales.ShellBack(cx),
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(prompts()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{
						TextFunc: func() string { return locales.TimelineNoPrompts(cx) },
						Disabled: func() bool { return true },
					}
				},
			},
			core.Each(prompts, func(p protocol.TimelinePrompt) int64 { return p.Seq },
				func(cx *core.Scope, item func() protocol.TimelinePrompt, _ func() int) core.Node {
					return motion.MenuItem{
						TestID:   fmt.Sprintf("timeline-prompt-%d", item().Seq),
						TextFunc: func() string { return item().Preview },
						OnSelect: func() { app.JumpToTimelinePrompt(core.Untracked(cx, sessionID), item().Seq) },
					}
				}),
		},
	}
}
