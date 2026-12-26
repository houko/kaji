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
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionQueueDrawer shows pending messages and lets the user reorder them without interrupting the active turn.
func sessionQueueDrawer(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool {
			ag := app.Session(sessionID())
			return ag != nil && len(ag.QueuedMessages) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			queued := func() []protocol.QueuedMessage {
				if ag := app.Session(sessionID()); ag != nil {
					return ag.QueuedMessages
				}
				return nil
			}
			return core.View{
				TestID: "session-queue-drawer",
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
							theme.Icon(lucide.ListOrdered, 13, colors.Muted),
							theme.Textf(func() string {
								if ag := app.Session(sessionID()); ag != nil {
									return locales.ComposerQueuedCount(cx, len(ag.QueuedMessages))
								}
								return ""
							}, 12, ui.Medium, colors.Muted),
						},
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(220)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.EachFunc(queued, func(q protocol.QueuedMessage) string {
										return app.ActiveHostID.Get() + ":" + sessionID() + ":" + q.ID
									}, workspace.EqualQueuedMessage, func(cx *core.Scope, item func() protocol.QueuedMessage, index func() int) core.Node {
										return queueRow(cx, app, sessionID, queued, item, index)
									}),
								},
							},
						},
					},
				},
			}
		},
	}
}

// uploadChips are the files that have not arrived in a draft: on their way, or failed with a button that tries again.
func uploadChips(app *state.AppState, uploads func() []state.ComposerUpload) core.Node {
	return core.Each(uploads, func(u state.ComposerUpload) string { return u.ID }, func(cx *core.Scope, item func() state.ComposerUpload, _ func() int) core.Node {
		up := core.Untracked(cx, item)
		remove := func() { app.Chat.CancelUpload(up.ID) }
		return core.Show{When: func() bool { return item().Error != "" }, Then: func(cx *core.Scope) core.Node {
			return workspace.ComposerChip(cx, "composer-upload-failed", lucide.TriangleAlert, ui.ColorsOf(cx).Danger, up.Name, remove, motion.IconButton{
				TestID:    "composer-upload-retry",
				Icon:      lucide.RotateCcw,
				Size:      16,
				LabelFunc: func() string { return locales.ComposerAttachmentRetry(cx) },
				Tooltip:   func() string { return locales.ComposerAttachmentRetry(cx) + ": " + item().Error },
				OnPress:   func() { app.Chat.RetryUpload(up.ID) },
			})
		}, Else: func(cx *core.Scope) core.Node {
			return workspace.ComposerChip(cx, "composer-upload", lucide.Paperclip, ui.ColorsOf(cx).Muted, up.Name+"…", remove)
		}}
	})
}

func queueRecovery(cx *core.Scope, app *state.AppState, id func() string) core.Node {
	key := func() string { return app.ActiveHostID.Get() + "/session:" + id() }
	return core.Show{When: func() bool { return id() != "" && len(app.Chat.Recovered(key())) > 0 }, Then: func(cx *core.Scope) core.Node {
		return motion.Action{TestID: "queue-recovered", Variant: ui.ButtonGhost, Size: ui.SizeSmall, Icon: lucide.Undo2, TextFunc: func() string {
			rows := app.Chat.Recovered(key())
			if len(rows) == 0 {
				return ""
			}
			return locales.QueueRecovered(cx) + " · " + rows[0].Text
		}, Disabled: func() bool {
			if app.SplitSessionID.Get() == id() && app.SplitPane.Get() == state.PaneSessionChat {
				return app.SplitDraft.Get() != "" || len(app.SplitAttachments.Get()) > 0
			}
			return app.ComposerDraft.Get() != "" || len(app.PendingAttachments.Get()) > 0
		}, OnPress: func() { app.Chat.RestoreQueued(key(), 0) }}
	}}
}
