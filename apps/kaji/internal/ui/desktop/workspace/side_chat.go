package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sideChatPane shows the open side chat beside its parent's conversation, as T3 Code's side chat tab in the right panel: its transcript, a composer for follow-ups, and Add to chat, Open in main view and Close.
func sideChatPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	convState := chat.NewConversationState(cx)
	draft := core.NewSignal(cx, "")
	composerFocused := core.NewSignal(cx, false)

	rows := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if id := app.SideChatID.Get(); id != "" {
			return app.TimelineSignal(id).Get()
		}
		return nil
	}, nil)
	cx.Effect(func() {
		app.SideChatID.Get()
		draft.Set("")
	})
	title := func() string {
		if side := app.SideChat(); side != nil {
			return side.Title
		}
		return locales.SideChatTitle(cx)
	}
	running := func() bool {
		side := app.SideChat()
		return side != nil && (side.Status == protocol.SessionStatusRunning || side.Status == protocol.SessionStatusInitializing)
	}
	awaitingInput := func() bool {
		side := app.SideChat()
		return side != nil && len(side.PendingQuestions) > 0
	}
	send := func() {
		text := draft.GetUntracked()
		draft.Set("")
		app.SendSideChatPrompt(app.SideChatID.GetUntracked(), text, func(text string) {
			if strings.TrimSpace(draft.GetUntracked()) == "" {
				draft.Set(text)
			}
		})
	}

	return core.View{
		TestID: "pane-side-chat",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
					Padding:    core.Symmetric(6, 12),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.MessagesSquare, 14, colors.Muted),
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					motion.Action{
						TestID:   "side-chat-add-to-chat",
						TextFunc: func() string { return locales.SideChatAddToChat(cx) },
						Icon:     lucide.MessageSquareShare,
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						Disabled: func() bool { return state.SideChatAnswer(rows.Get()) == "" },
						OnPress:  func() { app.AddSideChatToChat(app.SideChatID.GetUntracked()) },
					},
					motion.IconButton{
						TestID:    "side-chat-open-main",
						Icon:      lucide.Maximize2,
						Size:      26,
						LabelFunc: func() string { return locales.SideChatOpenMain(cx) },
						OnPress:   func() { app.OpenSideChatInMain(app.SideChatID.GetUntracked()) },
					},
					motion.IconButton{
						TestID:    "side-chat-close",
						Icon:      lucide.X,
						Size:      26,
						LabelFunc: func() string { return locales.ActionClose(cx) },
						OnPress:   app.CloseSideChat,
					},
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					chat.Conversation{
						TestID:       "side-chat-conversation",
						State:        convState,
						ContentWidth: 640,
						JumpLabel:    locales.ChatJumpToLatest(cx),
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 12, Padding: core.Symmetric(14, 14)},
								Children: []core.Node{
									core.Show{
										When: func() bool { return len(rows.Get()) == 0 && !running() },
										Then: func(cx *core.Scope) core.Node {
											return theme.Textf(func() string { return locales.SideChatEmpty(cx) }, 12.5, ui.Regular, colors.Muted)
										},
									},
									core.EachFunc(rows.Get, func(r protocol.TimelineRow) int64 { return r.Sequence }, reviewdata.EqualTimelineRow,
										func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
											return sideChatRow(cx, app, item)
										}),
									core.Show{
										When: running,
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													ui.Spinner{Size: 12},
													theme.Textf(func() string { return locales.SessionStatusRunning(cx) }, 12, ui.Regular, colors.Muted),
												},
											}
										},
									},
								},
							},
						},
					},
				},
			},
			// Questions need the full question cards of the main view; approvals also reach the parent's composer.
			core.Show{
				When: awaitingInput,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "side-chat-awaiting-input",
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 12), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
						},
						Children: []core.Node{
							theme.Textf(func() string { return locales.SideChatAwaitingInput(cx) }, 12, ui.Medium, colors.Text),
							core.View{Style: core.Style{FlexGrow: 1}},
							motion.Action{
								TextFunc: func() string { return locales.SideChatOpenMain(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.OpenSideChatInMain(app.SideChatID.GetUntracked()) },
							},
						},
					}
				},
			},
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 6, Right: 12, Bottom: 12, Left: 12}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: composerFocused.Get,
						Then: func(cx *core.Scope) core.Node {
							cx.OnKeyWith("mod+enter", core.KeyOptions{When: core.KeyAlways}, func() {
								if strings.TrimSpace(draft.GetUntracked()) != "" {
									send()
								}
							})
							return nil
						},
					},
					chat.Composer{
						TestID:             "side-chat-composer",
						OnFocus:            func() { composerFocused.Set(true) },
						OnBlur:             func() { composerFocused.Set(false) },
						State:              convState,
						Draft:              draft.Get,
						OnDraftChange:      draft.Set,
						SubmitBehaviorFunc: workspace.ReturnKey(cx, app),
						LabelFunc:          func() string { return locales.SideChatPlaceholder(cx) },
						PlaceholderFunc:    func() string { return locales.SideChatPlaceholder(cx) },
						SendLabelFunc:      func() string { return locales.SessionSend(cx) },
						StopLabelFunc:      func() string { return locales.SessionStop(cx) },
						Running:            running,
						OnSend:             send,
						OnStop:             func() { app.StopSideChat(app.SideChatID.GetUntracked()) },
						AutoFocus:          true,
						Accessory:          func(cx *core.Scope) core.Node { return allowChanges(cx, app, app.SideChat) },
					},
				},
			},
		},
	}
}

// allowChanges is the switch that lets the side chat side returns do more than read.
func allowChanges(cx *core.Scope, app *state.AppState, side func() *protocol.SessionSnapshot) core.Node {
	label := func() string { return locales.SideChatAllowChanges(cx) }
	return core.Show{When: func() bool { a := side(); return a != nil && a.SideChatOf != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(0, 6), FlexShrink: core.NoShrink}, Children: []core.Node{
			motion.Switch{
				TestID: "side-chat-allow-changes", LabelFunc: label, Size: ui.SizeSmall,
				Checked: func() bool { a := side(); return a != nil && !a.ReadOnly },
				OnChange: func(on bool) {
					if a := core.Untracked(cx, side); a != nil {
						app.AllowSideChatChanges(a.ID, on)
					}
				},
			},
			theme.Textf(label, 12, ui.Regular, ui.ColorsOf(cx).Muted),
		}}
	}}
}

// sideChatRow renders one entry of a side chat: the user's questions as outgoing bubbles, everything else as a subagent transcript does.
func sideChatRow(cx *core.Scope, app *state.AppState, item func() protocol.TimelineRow) core.Node {
	if item().Item.Type != protocol.TimelineUserMessage {
		return workspace.SubagentTimelineRow(cx, app, item)
	}
	return chat.Message{
		Outgoing: true,
		Children: []core.Node{
			chat.Bubble{
				Children: []core.Node{
					ui.TextView{
						DocumentFunc: func() textview.Document { return workspace.PlainDocument(item().Item.Text) },
						Selectable:   true,
						Styles:       textview.Styles{textview.PartParagraph: core.Style{FontSize: 13.5}},
					},
				},
			},
		},
	}
}

// sideChatsPanel lists the selected session's side chats in the composer track, each opening in the side pane.
func sideChatsPanel(cx *core.Scope, app *state.AppState, sideChats func() []protocol.SessionSnapshot) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "track-panel-side-chats",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			panelHeader(cx, func() string { return locales.SideChatsTitle(cx) }),
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(240)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.EachFunc(sideChats, func(a protocol.SessionSnapshot) string { return a.ID }, workspace.EqualSessionSnapshot,
								func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
									id := item().ID
									return motion.Button{
										TestID:    "side-chat-row-" + id,
										LabelFunc: func() string { return item().Title },
										OnPress:   func(core.PressEvent) { app.OpenSideChat(id) },
										Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(2, 0)},
										Children: []core.Node{
											theme.Icon(lucide.MessagesSquare, 14, colors.Muted),
											core.View{
												Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
												Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
													core.Show{
														When: func() bool { return item().LastAssistantText != "" },
														Then: func(cx *core.Scope) core.Node {
															return core.Text{ContentFunc: func() string { return item().LastAssistantText }, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
														},
													},
												},
											},
											motion.Badge{TextFunc: func() string { return workspace.ChildStatusLabel(cx, item()) }, VariantFunc: func() ui.BadgeVariant { return childStatusVariant(item()) }},
										},
									}
								}),
						},
					},
				},
			},
		},
	}
}
