package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pluginTimelineCard renders a timeline item a plugin appended: its title, text and plugin id.
func pluginTimelineCard(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID:    "timeline-plugin-" + itemFn().Item.ID,
		Style:     core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 4},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line(), Background: colors.Raised()} },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					theme.Icon(lucide.Puzzle, 13, colors.Muted),
					core.Text{
						ContentFunc: func() string {
							item := itemFn().Item
							if item.Title != "" {
								return item.Title
							}
							return item.PluginID
						},
						Style: core.Style{FontSize: 12.5, FontWeight: ui.Medium, FlexShrink: core.Shrink(1)},
					},
					core.Text{
						ContentFunc: func() string { return itemFn().Item.PluginID },
						Style:       core.Style{FontSize: 11},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
					},
				},
			},
			core.Show{
				When: func() bool { return itemFn().Item.Text != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: func() string { return itemFn().Item.Text }, Style: core.Style{FontSize: 12.5}}
				},
			},
		},
	}
}
