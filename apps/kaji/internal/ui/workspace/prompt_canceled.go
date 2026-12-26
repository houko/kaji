package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// promptCanceledRow is the timeline line of a prompt a plugin's session.turn.before dropped before it reached the session, naming the plugin and its reason.
func promptCanceledRow(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "prompt-canceled-" + itemFn().Item.ID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(lucide.MessageSquareX, 13, colors.Muted),
			core.Text{
				ContentFunc: func() string { return PromptCanceledText(cx, itemFn().Item) },
				Style:       core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Muted),
			},
		},
	}
}

func PromptCanceledText(cx *core.Scope, item protocol.TimelineItem) string {
	if item.Cancel != nil && item.Cancel.Reason != "" {
		return locales.PromptCanceledByPlugin(cx, item.PluginID, item.Cancel.Reason)
	}
	return locales.PromptCanceledByPluginNoReason(cx, item.PluginID)
}
