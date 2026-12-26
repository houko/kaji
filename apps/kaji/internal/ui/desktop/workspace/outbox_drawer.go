package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// outboxDrawer lists the composer's messages waiting for their host to connect, oldest first, each with Cancel (Alma's outbox per computer). They go out in this order once the host is back.
func outboxDrawer(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return len(app.Outbox.ForComposer()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "outbox-drawer",
				Style: core.Style{
					Gap:        4,
					Padding:    core.Symmetric(6, 16),
					Borders:    core.Edges{Top: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							theme.Icon(lucide.CloudOff, 13, colors.Muted),
							theme.Textf(func() string { return locales.OutboxWaiting(cx) }, 12, ui.Medium, colors.Muted),
						},
					},
					core.EachFunc(app.Outbox.ForComposer, func(e state.OutboxEntry) string { return e.ID }, workspace.EqualOutboxEntry,
						func(cx *core.Scope, item func() state.OutboxEntry, _ func() int) core.Node {
							return core.View{
								TestID: "outbox-entry",
								Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									theme.Icon(lucide.Clock, 12, colors.Faint),
									core.Text{
										ContentFunc: func() string { return item().Summary() },
										MaxLines:    1,
										Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
									core.Show{
										When: func() bool { return len(item().Files)+len(item().Attachments) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, FlexShrink: core.NoShrink},
												Children: []core.Node{
													theme.Icon(lucide.Paperclip, 12, colors.Muted),
													theme.Textf(func() string { return locales.OutboxAttachmentCount(cx, len(item().Files)+len(item().Attachments)) }, 11.5, ui.Regular, colors.Muted),
												},
											}
										},
									},
									motion.Action{
										TestID:   "outbox-cancel",
										TextFunc: func() string { return locales.ActionCancel(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.Outbox.Cancel(item().ID) },
									},
								},
							}
						}),
				},
			}
		},
	}
}
