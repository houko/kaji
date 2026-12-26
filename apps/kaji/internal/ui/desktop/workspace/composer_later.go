package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sendLaterMenu offers times to send the composer's message at (Alma's scheduled messages), each showing the time it stands for. A new session has no one to keep the message yet, so only a session's composer has it.
func sendLaterMenu(cx *core.Scope, app *state.AppState, empty func() bool, closeMenu func()) core.Node {
	return core.Show{
		When: func() bool { return app.SelectedSessionID.Get() != "" && !empty() },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			now := time.Now()
			items := []core.Node{}
			for _, preset := range state.SnoozePresets(now) {
				items = append(items, motion.MenuItem{
					TestID:   "composer-later-" + preset.ID,
					TextFunc: func() string { return shellkit.SnoozePresetName(cx, preset.ID) },
					Trailing: core.Text{Content: shellkit.WakeLabel(cx, preset.Until, now), MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: theme.Colored(colors.Muted)},
					OnSelect: func() {
						closeMenu()
						app.SendLater(app.SelectedSessionID.GetUntracked(), preset.Until)
					},
				})
			}
			items = append(items, ui.MenuSeparator{}, motion.MenuItem{
				TestID:   "composer-later-custom",
				Icon:     lucide.CalendarClock,
				TextFunc: func() string { return locales.InboxSnoozeCustom(cx) },
				OnSelect: func() {
					closeMenu()
					app.Shell.SendLaterSession.Set(app.SelectedSessionID.GetUntracked())
				},
			})
			return motion.Submenu{
				TestID:   "composer-send-later",
				Text:     locales.ComposerSendLater(cx),
				Icon:     lucide.Clock,
				Back:     locales.ShellBack(cx),
				Children: items,
			}
		},
	}
}

// laterDrawer lists the messages that wait for their time, the next one first.
func laterDrawer(cx *core.Scope, app *state.AppState, sessionID func() string, waiting func() []protocol.LaterMessage) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "session-later-drawer",
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(6, 16), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{core.Scroll{
			Style: core.Style{MaxHeight: core.Pt(220)},
			Children: []core.Node{core.View{
				Style: core.Style{Gap: 4},
				Children: []core.Node{
					core.EachFunc(waiting, func(m protocol.LaterMessage) string { return sessionID() + ":" + m.ID }, workspace.EqualLaterMessage,
						func(cx *core.Scope, item func() protocol.LaterMessage, _ func() int) core.Node {
							return laterRow(cx, app, core.Untracked(cx, sessionID), item)
						}),
				},
			}},
		}},
	}
}

func laterRow(cx *core.Scope, app *state.AppState, owner string, item func() protocol.LaterMessage) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().ID
	return core.View{
		TestID: "later-row-" + id,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1), Gap: 1, Padding: core.Symmetric(3, 4)},
				Children: []core.Node{
					core.Text{TestID: "later-text-" + id, ContentFunc: func() string { return state.LaterPreview(item()) }, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)},
					core.Text{
						TestID: "later-time-" + id,
						ContentFunc: func() string {
							m := item()
							if m.Error != "" {
								return locales.LaterNotSent(cx, m.Error)
							}
							return shellkit.WakeLabel(cx, m.SendAt, time.Now())
						},
						MaxLines: 2, Style: core.Style{FontSize: 11},
						StyleFunc: func() core.Style {
							if item().Error != "" {
								return core.Style{Color: colors.Danger()}
							}
							return core.Style{Color: colors.Muted()}
						},
					},
				},
			},
			motion.Action{
				TestID: "later-edit", TextFunc: func() string { return locales.QueueEdit(cx) }, Icon: lucide.Pencil,
				Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				OnPress: func() { app.EditLater(owner, item()) },
			},
			motion.Action{
				TestID: "later-send-now", TextFunc: func() string { return locales.QueueSendNow(cx) },
				Variant: ui.ButtonOutline, Size: ui.SizeSmall,
				OnPress: func() { app.SendLaterNow(owner, id) },
			},
			motion.IconButton{
				TestID: "later-withdraw", Icon: lucide.X, Size: 22,
				LabelFunc: func() string { return locales.LaterWithdraw(cx) },
				OnPress:   func() { app.WithdrawLater(owner, item()) },
			},
		},
	}
}
