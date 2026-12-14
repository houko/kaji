package workspace

import (
	"fmt"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	diagram "github.com/nsgo-dev/nsgo-diagram"
	formula "github.com/nsgo-dev/nsgo-formula"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/apps/kaji/internal/chatview"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// chatPane renders the Paseo agent conversation surface with multi-agent tabs,
// streaming Markdown/Mermaid/Math timeline, collapsible reasoning, tool cards,
// interactive permission prompts, and the full-featured composer.
// chatPane is the selected agent's conversation over convState, the transcript state the workspace keeps for the composer dock under every pane.
func chatPane(cx *core.Scope, app *state.AppState, isCompact func() bool, convState *chat.ConversationState) core.Node {
	colors := ui.ColorsOf(cx)
	dropActive := core.NewSignal(cx, false)

	workspaceAgents := core.NewMemoFunc(cx, func() []protocol.AgentSnapshot {
		wsID := app.SelectedWorkspaceID.Get()
		var out []protocol.AgentSnapshot
		for _, a := range app.Agents.Get() {
			// Side chats open beside their parent and are listed under it, not as tabs.
			if a.WorkspaceID == wsID && !a.Archived && a.SideChatOf == "" {
				out = append(out, a)
			}
		}
		return out
	}, nil)

	conversation := newAgentConversation(cx, app, app.SelectedAgentID.Get, convState)
	activeTimeline, timelineView := conversation.Timeline, conversation.View

	return core.View{
		TestID: "pane-chat",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		OnFileDragEnter: func() {
			dropActive.Set(true)
		},
		OnFileDragLeave: func() {
			dropActive.Set(false)
		},
		OnFileDrop: func(uris []string) {
			dropActive.Set(false)
			attached := 0
			for _, u := range uris {
				f, err := core.FileFromURL(u)
				if err == nil && f.Path != "" {
					app.AttachLocalFile(f.Path)
					attached++
				}
			}
			if attached > 0 {
				app.NotifyInfo(locales.ChatFilesAttached(cx, attached))
			}
		},
		Children: []core.Node{
			// File Drop Overlay (shown while dragging files over the Chat pane)
			core.Show{
				When: dropActive.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "chat-file-drop-overlay",
						Style: core.Style{
							Position:       core.Absolute,
							Top:            core.Pt(10),
							Right:          core.Pt(10),
							Bottom:         core.Pt(10),
							Left:           core.Pt(10),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							CornerRadius:   12,
							BorderWidth:    2,
							Gap:            8,
							ZIndex:         30,
							Opacity:        core.Alpha(0.95),
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Background:  colors.Raised(),
								BorderColor: colors.Accent(),
							}
						},
						Children: []core.Node{
							ui.Icon(lucide.Upload, 28, colors.Accent),
							ui.Textf(func() string { return locales.ChatDropFilesTitle(cx) }, 15, ui.Semibold, colors.Text),
							ui.Textf(func() string { return locales.ChatDropFilesHint(cx) }, 12.5, ui.Regular, colors.Muted),
						},
					}
				},
			},
			// Sub-header: the agent pills and New Agent, then find, the context ring and ⋯
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 12),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Scroll{
						Horizontal: true,
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Each(workspaceAgents.Get, func(a protocol.AgentSnapshot) string { return a.ID },
										func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
											selected := func() bool { return app.SelectedAgentID.Get() == item().ID }
											dotCol := func() core.Color {
												return theme.StateBucketDot(protocol.AgentStateBucket(item()), cx.Dark(), ui.ColorsOf(cx).Faint())
											}
											pill := motion.Button{
												TestID:    "agent-tab-" + item().ID,
												LabelFunc: func() string { return item().Title },
												OnPress:   func(core.PressEvent) { app.SelectAgent(item().ID) },
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          6,
													Padding:      core.Symmetric(4, 10),
													CornerRadius: 999,
													BorderWidth:  1,
												},
												StyleFunc: func() core.Style {
													if selected() {
														return core.Style{Background: colors.Raised(), BorderColor: colors.Border(), Color: colors.Text()}
													}
													return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
												},
												Children: []core.Node{
													core.View{
														Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
														StyleFunc: func() core.Style { return core.Style{Background: dotCol()} },
													},
													core.Text{
														ContentFunc: func() string { return item().Title },
														MaxLines:    1,
														Style:       core.Style{FontSize: 12, MaxWidth: core.Pt(180)},
													},
													agentMutedGlyph(cx, item),
													core.Show{
														When: func() bool { return len(app.AgentPRRefsFor(item().ID)) > 0 },
														Then: func(cx *core.Scope) core.Node { return agentPRBadge(cx, app, item().ID) },
													},
												},
											}
											return ui.ContextMenu{
												Trigger: pill,
												Children: []core.Node{
													agentMenuItems(cx, app, func() string { return item().ID }, func(action string) string { return "agent-tab-" + action + "-" + item().ID }),
													ui.MenuSeparator{},
													openInSplitItem(cx, app, "agent-tab-split-"+item().ID, func() string { return item().ID }),
													agentMuteMenu(cx, app, item),
													core.Show{
														When: func() bool { return !selected() },
														Then: func(cx *core.Scope) core.Node {
															return ui.MenuItem{
																TestID:   "agent-tab-reference-" + item().ID,
																Icon:     lucide.AtSign,
																TextFunc: func() string { return locales.ComposerReferenceAgent(cx) },
																OnSelect: func() { app.AttachAgentRef(item().ID) },
															}
														},
													},
												},
											}
										}),
								},
							},
						},
					},
					motion.IconButton{
						TestID:    "btn-new-agent",
						Icon:      lucide.Plus,
						Size:      24,
						LabelFunc: func() string { return locales.AgentNew(cx) },
						OnPress:   app.StartNewAgentDraft,
					},
					core.Show{
						When: func() bool { return app.SelectedAgent() != nil },
						Then: func(cx *core.Scope) core.Node {
							rewind := func() {
								if row, ok := lastPromptRow(activeTimeline.GetUntracked()); ok {
									app.RewindTargetRow.Set(&row)
								}
							}
							return chatHeader(cx, app, isCompact, convState, rewind, timelineView.Get)
						},
					},
				},
			},

			// Child agents link back to their parent and can detach; the parent's subagents live in the composer track.
			subagentParentCallout(cx, app),

			// Conversation viewport
			conversation.Viewport(cx, "agent-conversation", 760, func(cx *core.Scope) core.Node { return emptyChatState(cx, app) }, func() bool { return isCompact == nil || !isCompact() }),

			// Review findings of an agent under review
			reviewRunBar(cx, app),
		},
	}
}

// ComposerDock is the dock at the bottom of the workspace: the attention slot while slotShown, the tray of what goes on without the user, the phone's full-width Ship button while shipShown, and the selected agent's composer, over conv's transcript when it stands over one (nil for none). A sent draft denies the permission on show in the slot with the draft as the reason, as its placeholder says.
func ComposerDock(cx *core.Scope, app *state.AppState, conv *chat.ConversationState, slotShown, shipShown func() bool) core.Node {
	timeline := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if id := app.SelectedAgentID.Get(); id != "" {
			return app.TimelineSignal(id).Get()
		}
		return nil
	}, nil)
	isRunning := func() bool {
		ag := app.SelectedAgent()
		return ag != nil && (ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing)
	}
	// Composer prompt recall (Up/Down from an empty composer through the prompts already sent).
	var recall chatview.Recall
	composerFocused := core.NewSignal(cx, false)
	editor := &core.Ref{}
	// The composer takes the keyboard back when the attention slot hands it over.
	cx.Effect(func() {
		if app.Shell.FocusComposer.Get() {
			cx.Untrack(func() {
				app.Shell.FocusComposer.Set(false)
				editor.Focus()
			})
		}
	})
	// The composer stays under every pane; another pane taking the main view takes the keyboard from it, so that pane's keys (Review's j, k and mod+enter) work at once.
	cx.Effect(func() {
		if app.ActivePane.Get() != state.PaneChat {
			cx.Untrack(func() {
				if editor.HoldsFocus() {
					editor.Blur()
				}
			})
		}
	})
	mentions, triggers := composerTriggers(cx, app)
	// "#" lists the forge's items, which a list asks for once per query, so they load when the composer takes the focus over a checkout with a forge, again once they are a minute old, rather than on each keystroke.
	cx.Effect(func() {
		if composerFocused.Get() && app.CurrentForge() != nil {
			app.EnsureForgeItems()
		}
	})
	// "/" also lists the board cards to run while an agent is on screen: the project's boards load the first time the composer takes the focus, as loading them creates the default board, and board.changed events keep them current after that.
	cx.Effect(func() {
		if !composerFocused.Get() || app.SelectedAgentID.Get() == "" || app.SelectedWorkspaceID.Get() == "" {
			return
		}
		cx.Untrack(func() {
			if ws := app.SelectedWorkspace(); ws != nil && ws.ProjectID != "" && app.Boards.Boards(ws.ProjectID) == nil {
				app.Boards.Load(ws.ProjectID)
			}
		})
	})
	cx.Effect(func() {
		app.SelectedAgentID.Get()
		recall.Reset()
	})
	recallKey := func(up bool) {
		text, ok := recall.Key(up, app.ComposerDraft.GetUntracked(), func() []string {
			return chatview.SentMessages(timeline.GetUntracked())
		})
		if ok {
			app.ComposerDraft.Set(text)
		}
	}
	placeholder := func() string {
		if app.Slot.DeniesOnSend() {
			return locales.AttentionDenyPlaceholder(cx)
		}
		return locales.ComposerPlaceholder(cx)
	}
	return core.View{
		Style: core.Style{
			Padding:    core.Edges{Top: 6, Right: 12, Bottom: 12, Left: 12},
			FlexShrink: core.NoShrink,
			AlignItems: core.AlignCenter,
			Gap:        6,
		},
		Children: []core.Node{
			core.Show{When: slotShown, Then: func(cx *core.Scope) core.Node { return AttentionSlot(cx, app) }},
			composerTray(cx, app, timeline.Get),
			core.Show{When: shipShown, Then: func(cx *core.Scope) core.Node { return PrimaryAction(cx, app, true) }},
			composerDropTarget(cx, app, core.View{
				StyleFunc: func() core.Style {
					if app.ActivePane.Get() == state.PaneDesign {
						return core.Style{Display: core.DisplayNone}
					}
					return core.Style{}
				},
				Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760)},
				// Focus anywhere in the composer, its accessories included, makes this the focused chat pane; the composer's own keys, Up and Down recall over an empty or recalled draft among them, follow its editor's focus.
				OnFocusIn: func() { app.FocusedChatPane.Set(state.ChatPaneMain) },
				Children: []core.Node{
					core.Show{
						When: func() bool { return composerFocused.Get() && recall.Active(app.ComposerDraft.Get()) },
						Then: func(cx *core.Scope) core.Node {
							cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() { recallKey(true) })
							cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways}, func() { recallKey(false) })
							return core.View{}
						},
					},
					core.Show{
						When: composerFocused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ComposerBindings(app, func(id string) { runComposerAction(app, id) })
						},
					},
					chat.Composer{
						TestID:          "agent-composer",
						Ref:             editor,
						OnFocus:         func() { composerFocused.Set(true) },
						OnBlur:          func() { composerFocused.Set(false) },
						OnPaste:         app.AttachPasted,
						State:           conv,
						Draft:           app.ComposerDraft.Get,
						OnDraftChange:   app.UpdateComposerDraft,
						Label:           locales.ComposerPlaceholder(cx),
						PlaceholderFunc: placeholder,
						SendLabel:       locales.AgentSend(cx),
						StopLabel:       locales.AgentStop(cx),
						Running:         isRunning,
						SendDisabled:    app.SelectedAgentMoved,
						OnSend: func() {
							if draft := app.ComposerDraft.GetUntracked(); !app.Slot.DenyWithReason(draft) {
								app.SendPrompt(draft)
							}
						},
						OnStop:         app.StopActiveAgent,
						HasAttachments: func() bool { return len(app.PendingAttachments.Get()) > 0 },
						Attachments: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Padding: core.Symmetric(4, 8)},
								Children: []core.Node{
									core.Each(app.PendingAttachments.Get, state.AttachmentKey,
										func(cx *core.Scope, item func() protocol.AgentAttachment, _ func() int) core.Node {
											return composerAttachmentChip(cx, item(), func() { app.RemovePendingAttachment(item()) })
										}),
								},
							}
						},
						OnDropFiles: func(uris []string) {
							for _, uri := range uris {
								if f, err := core.FileFromURL(uri); err == nil && f.Path != "" {
									app.AttachLocalFile(f.Path)
								}
							}
						},
						SuggestLabel: locales.ComposerSuggestMentions(cx),
						Suggest:      mentions,
						Triggers:     triggers,
						Accessory: func(cx *core.Scope) core.Node {
							return composerAccessories(cx, app)
						},
						Trailing: func(cx *core.Scope) core.Node {
							return composerTrailing(cx, app)
						},
					},
				},
			}),
		},
	}
}

func emptyChatState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	// The example prompts drive the demo provider's scripted turns, so only a demo agent offers them; any other agent offers the latest saved prompts.
	demo := func() bool {
		if a := app.SelectedAgent(); a != nil {
			return a.Provider == "demo"
		}
		return app.ComposerProvider.Get() == "demo"
	}
	examples := []struct {
		label  func() string
		prompt string
	}{
		{func() string { return locales.ChatDemoPromptInspect(cx) }, "Inspect the files in this workspace and summarize the architecture."},
		{func() string { return locales.ChatDemoPromptDiff(cx) }, "Review the current git changes and call out any risks or missing tests."},
		{func() string { return locales.ChatDemoPromptPermission(cx) }, "Run shell verification check with permission."},
	}
	exampleChips := make([]core.Node, 0, len(examples))
	for _, ex := range examples {
		e := ex
		exampleChips = append(exampleChips, ui.Button{
			TextFunc: e.label,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			OnPress:  func() { app.SendPrompt(e.prompt) },
		})
	}
	chipRow := core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 8, Margin: core.Edges{Top: 8}}
	return core.View{
		Style: core.Style{
			Padding:        core.Symmetric(48, 24),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            10,
		},
		Children: []core.Node{
			ui.Icon(lucide.Sparkles, 24, colors.Muted),
			ui.Textf(func() string { return locales.AgentNoMessages(cx) }, 16, ui.Medium, colors.Text),
			ui.Textf(func() string { return locales.AgentNoMessagesHint(cx) }, 13, ui.Regular, colors.Muted),
			core.Show{
				When: demo,
				Then: func(cx *core.Scope) core.Node { return core.View{Style: chipRow, Children: exampleChips} },
				Else: func(cx *core.Scope) core.Node {
					return core.View{Style: chipRow, Children: []core.Node{
						core.Each(func() []protocol.SavedPrompt { return app.Prompts.Recent(3) }, func(sp protocol.SavedPrompt) string { return sp.Name },
							func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
								return ui.Button{
									TestID:   "empty-chat-prompt-" + item().Name,
									TextFunc: func() string { return item().DisplayTitle() },
									Icon:     lucide.ScrollText,
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									OnPress:  func() { app.Prompts.Start(item().Name, state.PromptRun, nil) },
								}
							}),
					}}
				},
			},
		},
	}
}

func timelineRowNode(cx *core.Scope, app *state.AppState, agentID func() string, itemFn func() protocol.TimelineRow, conv *chat.ConversationState, promptRefs map[int64]*core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	row := itemFn()
	if row.Item.Limit != nil {
		return turnLimitRow(cx, itemFn)
	}
	switch row.Item.Type {
	case protocol.TimelineUserMessage:
		ref := &core.Ref{}
		seq := row.Sequence
		promptRefs[seq] = ref
		cx.Cleanup(func() {
			if promptRefs[seq] == ref {
				delete(promptRefs, seq)
			}
		})
		message := chat.Message{
			Outgoing: true,
			Children: []core.Node{
				chat.Bubble{
					Children: []core.Node{
						// A TextView, not a Text, so the transcript's find reaches prompts; the prompt shows as written.
						ui.TextView{
							DocumentFunc: func() textview.Document { return plainDocument(itemFn().Item.Text) },
							Selectable:   true,
							Styles:       textview.Styles{textview.PartParagraph: core.Style{FontSize: 14}},
						},
						core.Show{
							When: func() bool { return len(itemFn().Item.Attachments) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 6}},
									Children: []core.Node{
										core.Each(func() []protocol.AgentAttachment { return itemFn().Item.Attachments },
											func(a protocol.AgentAttachment) string { return state.AttachmentKey(a) + a.Name },
											func(cx *core.Scope, aFn func() protocol.AgentAttachment, _ func() int) core.Node {
												att := aFn()
												if att.Type == protocol.AttachmentAgentRef {
													return ui.Button{
														Text:    state.ContextAttachmentLabel(att),
														Icon:    contextAttachmentIcon(att),
														Variant: ui.ButtonOutline,
														Size:    ui.SizeSmall,
														OnPress: func() {
															app.OpenAgentDeepLink(app.AgentRefChipLink(att.Path))
														},
													}
												}
												if protocol.IsContextAttachment(att) {
													return sentQuoteChip(cx, att)
												}
												if protocol.IsForgeAttachment(att) {
													icon := lucide.CircleDot
													if att.Type == protocol.AttachmentForgeChangeRequest {
														icon = lucide.GitPullRequest
													}
													return ui.Button{
														Text:    state.ForgeAttachmentLabel(att),
														Icon:    icon,
														Variant: ui.ButtonOutline,
														Size:    ui.SizeSmall,
														OnPress: func() {
															if att.URL != "" {
																cx.OpenURL(att.URL, nil)
															}
														},
													}
												}
												return ui.Button{
													Text:    nonEmpty(att.Name, filepath.Base(att.Path)),
													Icon:    lucide.Paperclip,
													Variant: ui.ButtonOutline,
													Size:    ui.SizeSmall,
													OnPress: func() {
														aCopy := att
														app.LightboxAttachment.Set(&aCopy)
													},
												}
											}),
									},
								}
							},
						},
					},
				},
			},
		}
		// The message's menu copies a link that opens its prompt as a new draft (T3 Code "Copy prompt link" on sent messages).
		return core.View{Ref: ref, TestID: "user-message", Children: []core.Node{ui.ContextMenu{
			Trigger: message,
			Children: []core.Node{
				ui.MenuItem{
					TestID:   "message-copy-prompt-link",
					Icon:     lucide.Link,
					TextFunc: func() string { return locales.ComposerCopyPromptLink(cx) },
					OnSelect: func() {
						cx.SetClipboard(app.MessagePromptLink(core.Untracked(cx, agentID), itemFn().Item.Text))
						app.NotifyInfo(locales.ComposerPromptLinkCopied(cx))
					},
				},
			},
		}}}

	case protocol.TimelineReasoning:
		return chat.Reasoning{
			Conversation: conv,
			Text:         func() string { return itemFn().Item.Text },
			Status: func() chat.Status {
				if itemFn().Item.Streaming {
					return chat.Running
				}
				return chat.Completed
			},
			Label:   func() string { return locales.AgentReasoning(cx) },
			Summary: func() string { return locales.AgentReasoning(cx) },
		}

	case protocol.TimelineAssistantMessage:
		selection := core.NewSignalFunc(cx, core.TextSelection{}, nil)
		return chat.Message{
			Children: []core.Node{
				core.View{
					Style: core.Style{Position: core.Relative},
					Children: []core.Node{
						ui.TextView{
							TestID:          "assistant-message",
							MarkdownFunc:    func() string { return itemFn().Item.Text },
							Options:         textview.Options{Streaming: row.Item.Streaming},
							FadeIn:          140 * time.Millisecond,
							Selectable:      true,
							OnTextSelection: selection.Set,
							Plugins:         []textview.Plugin{formula.Plugin(), diagram.Plugin()},
							OnLinkPress:     func(e textview.LinkPressEvent) { openReplyLink(cx, app, e.URL) },
							RenderImage:     func(cx *core.Scope, img textview.Image) core.Node { return replyImage(cx, app, img) },
							Extensions:      []textview.Extension{redactedExtension},
							RenderCustom:    redactedChip,
						},
						quoteSelectionButton(cx, app, agentID, itemFn, selection),
					},
				},
				// Clickable file-path chips extracted from assistant response (opens directly in Editor!)
				core.Show{
					When: func() bool { return len(extractFileLinkTokens(itemFn().Item.Text)) > 0 },
					Then: func(cx *core.Scope) core.Node {
						links := extractFileLinkTokens(itemFn().Item.Text)
						chips := make([]core.Node, 0, len(links))
						for _, lnk := range links {
							path := lnk
							chips = append(chips, ui.Button{
								Text:    path,
								Icon:    lucide.FileCode,
								Variant: ui.ButtonOutline,
								Size:    ui.SizeSmall,
								OnPress: func() { app.OpenFileLink(path) },
							})
						}
						return core.View{
							Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 6}},
							Children: chips,
						}
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 8, Margin: core.Edges{Top: 4}},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 4},
							Children: []core.Node{
								motion.IconButton{
									Icon:      lucide.Copy,
									Size:      24,
									LabelFunc: func() string { return locales.AgentCopyMessage(cx) },
									OnPress: func() {
										cx.SetClipboard(itemFn().Item.Text)
										app.NotifyInfo(locales.ChatCopiedResponse(cx))
									},
								},
								motion.IconButton{
									Icon:      lucide.Volume2,
									Size:      24,
									LabelFunc: func() string { return locales.ChatReadAloud(cx) },
									OnPress: func() {
										app.SpeakText(itemFn().Item.Text)
									},
								},
								motion.IconButton{
									Icon:      lucide.GitFork,
									Size:      24,
									LabelFunc: func() string { return locales.ChatForkFromHere(cx) },
									OnPress: func() {
										if id := core.Untracked(cx, agentID); id != "" {
											app.ForkAgent(id, itemFn().Sequence)
										}
									},
								},
								// The rewind dialog acts on the agent in the main view, so the split's rows leave it out.
								core.Show{
									When: func() bool { return agentID() == app.SelectedAgentID.Get() },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											Icon:      lucide.RotateCcw,
											Size:      24,
											LabelFunc: func() string { return locales.ChatRewindToHere(cx) },
											OnPress: func() {
												rCopy := itemFn()
												app.RewindTargetRow.Set(&rCopy)
											},
										}
									},
								},
							},
						},
						// Turn footer: the turn's change chip (shown once the turn's final reply carries its metrics) and its metrics (model · duration · tokens · cost)
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap},
							Children: []core.Node{
								core.Show{
									When: func() bool { return itemFn().Item.TurnDurationMs > 0 },
									Then: func(cx *core.Scope) core.Node {
										return turnDiffChip(cx, app, func() string { return itemFn().Item.TurnID })
									},
								},
								ui.Textf(func() string {
									it := itemFn().Item
									var parts []string
									if it.TurnModel != "" {
										parts = append(parts, it.TurnModel)
									}
									if it.TurnDurationMs > 0 {
										parts = append(parts, fmt.Sprintf("%.1fs", float64(it.TurnDurationMs)/1000.0))
									}
									if it.TurnUsage != nil {
										if it.TurnUsage.InputTokens > 0 || it.TurnUsage.OutputTokens > 0 {
											parts = append(parts, fmt.Sprintf("%d in / %d out", it.TurnUsage.InputTokens, it.TurnUsage.OutputTokens))
										}
										if it.TurnUsage.TotalCostUSD > 0 {
											parts = append(parts, fmt.Sprintf("$%.4f", it.TurnUsage.TotalCostUSD))
										}
									}
									return strings.Join(parts, " · ")
								}, 11, ui.Regular, colors.Muted),
							},
						},
					},
				},
			},
		}

	case protocol.TimelineToolCall:
		expanded := core.NewSignal(cx, false)
		return core.View{
			Style: core.Style{
				CornerRadius: 8,
				BorderWidth:  1,
				Overflow:     core.Hidden,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				motion.Button{
					LabelFunc: func() string { return itemFn().Item.ToolName },
					OnPress:   func(core.PressEvent) { expanded.Update(func(v bool) bool { return !v }) },
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Symmetric(8, 10),
						Gap:            8,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								ui.Icon(toolIcon(row.Item.Detail), 14, colors.Muted),
								core.Text{
									ContentFunc: func() string { return itemFn().Item.ToolName },
									Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
								core.Text{
									ContentFunc: func() string { return toolSummary(itemFn().Item.Detail) },
									MaxLines:    1,
									Style:       core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
								},
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
							Children: []core.Node{
								ui.Badge{
									TextFunc: func() string { return string(itemFn().Item.ToolStatus) },
								},
								core.Show{
									When: func() bool { return providerSubagentFor(app, itemFn()) != "" },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											TestID:    "tool-open-subagent",
											Icon:      lucide.Workflow,
											Size:      22,
											LabelFunc: func() string { return locales.ToolOpenSubagent(cx) },
											OnPress: func() {
												r := itemFn()
												if id := providerSubagentFor(app, r); id != "" {
													app.OpenSubagentTranscript(r.AgentID, id)
												}
											},
										}
									},
								},
								motion.IconButton{
									TestID:    "tool-inspect-" + strings.ToLower(row.Item.ToolName),
									Icon:      lucide.Maximize2,
									Size:      22,
									LabelFunc: func() string { return locales.ToolInspectTitle(cx) },
									OnPress: func() {
										rCopy := itemFn()
										app.InspectedToolRow.Set(&rCopy)
									},
								},
							},
						},
					},
				},
				motion.Reveal{
					When: expanded.Get,
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Padding: core.All(10),
								Borders: core.Edges{Top: 1},
							},
							StyleFunc: func() core.Style {
								return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										if d := itemFn().Item.Detail; d != nil {
											var parts []string
											if d.Command != "" {
												parts = append(parts, "$ "+d.Command)
											}
											if d.OldString != "" || d.NewString != "" {
												if d.FilePath != "" {
													parts = append(parts, "--- "+d.FilePath)
												}
												if d.OldString != "" {
													parts = append(parts, "- "+d.OldString)
												}
												if d.NewString != "" {
													parts = append(parts, "+ "+d.NewString)
												}
											}
											if d.Output != "" {
												parts = append(parts, d.Output)
											}
											if d.ExitCode != nil {
												parts = append(parts, fmt.Sprintf("[exit %d]", *d.ExitCode))
											}
											if len(parts) > 0 {
												return strings.Join(parts, "\n")
											}
											if d.FilePath != "" {
												return d.FilePath
											}
										}
										return "(no output)"
									},
									Style:     core.Style{FontFamily: ui.Mono, FontSize: 11.5},
									StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
								},
							},
						}
					},
				},
			},
		}

	case protocol.TimelineTodo:
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.Each(func() []protocol.TodoItem { return itemFn().Item.Todos }, func(t protocol.TodoItem) string { return t.ID },
					func(cx *core.Scope, tItem func() protocol.TodoItem, _ func() int) core.Node {
						return core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								ui.IconOf(func() *core.SVG {
									if tItem().Status == "completed" {
										return lucide.CircleCheck()
									}
									return lucide.Circle()
								}, 14, func() core.Color {
									if tItem().Status == "completed" {
										return theme.StatusSuccess(cx.Dark())
									}
									return colors.Muted()
								}),
								core.Text{
									ContentFunc: func() string { return tItem().Content },
									Style:       core.Style{FontSize: 12.5},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
							},
						}
					}),
			},
		}

	case protocol.TimelineError:
		message := []core.Node{
			core.Text{
				ContentFunc: func() string { return timelineErrorText(cx, itemFn().Item) },
				Style:       core.Style{FontSize: 12.5},
				StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
			},
		}
		// Error rows never change once appended, so the optional detail line is decided when the row is built.
		if timelineErrorDetail(cx, itemFn().Item) != "" {
			message = append(message, core.Text{
				ContentFunc: func() string { return timelineErrorDetail(cx, itemFn().Item) },
				Style:       core.Style{FontSize: 11.5},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			})
		}
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			StyleFunc: func() core.Style {
				return core.Style{BorderColor: theme.StatusDanger(cx.Dark())}
			},
			Children: []core.Node{
				ui.Icon(lucide.CircleAlert, 15, func() core.Color { return theme.StatusDanger(cx.Dark()) }),
				core.View{
					Style:    core.Style{Direction: core.Column, Gap: 2, FlexShrink: core.Shrink(1)},
					Children: message,
				},
			},
		}

	case protocol.TimelinePlugin:
		return pluginTimelineCard(cx, itemFn)

	case protocol.TimelineUsageResumed:
		return usageLimitResumedRow(cx)

	case protocol.TimelineCompaction:
		return compactionCard(cx, itemFn)

	case protocol.TimelineGoalTurn:
		return goalTurnRow(cx, itemFn)

	case protocol.TimelineGoalAchieved:
		return goalAchievedDivider(cx, itemFn)

	case protocol.TimelineVisual:
		return visualTimelineCard(cx, app, itemFn)

	case protocol.TimelineAutoReview:
		return autoReviewRow(cx, itemFn)

	case protocol.TimelinePromptCanceled:
		return promptCanceledRow(cx, itemFn)

	case protocol.TimelineRestack:
		return restackTimelineCard(cx, app, itemFn)

	default:
		return core.View{
			Style: core.Style{Padding: core.Symmetric(4, 8), AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return itemFn().Item.Text },
					Style:       core.Style{FontSize: 11.5},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
				},
			},
		}
	}
}

// composerAccessories are the composer's left controls: attach files, and the agent configuration chip.
func composerAccessories(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Attach files and images (uploaded as binary file transfers).
			motion.IconButton{
				TestID:    "btn-attach-file",
				Icon:      lucide.Paperclip,
				Size:      26,
				LabelFunc: func() string { return locales.ComposerAttach(cx) },
				OnPress: func() {
					cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: locales.ComposerAttach(cx)}, func(files []core.File, err error) {
						if err != nil {
							return
						}
						for _, f := range files {
							if f.Path != "" {
								app.AttachLocalFile(f.Path)
							}
						}
					})
				},
			},
			composerConfigMenu(cx, app),
		},
	}
}

// composerTrailing is the microphone, which dictates on a press and opens the voice conversation on a long press, and Send's ▾, both just before Send or Stop.
func composerTrailing(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	recording := app.VoiceRecording.Get
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
		Children: []core.Node{
			ui.Press{
				TestID: "composer-mic",
				LabelFunc: func() string {
					if recording() {
						return locales.ComposerVoiceStop(cx)
					}
					return locales.ComposerVoice(cx)
				},
				Selected:    recording,
				Tooltip:     ui.Textf(func() string { return locales.ComposerMicHint(cx) }, 12, ui.Regular, colors.Text),
				OnPress:     func() { app.ToggleVoiceDictation(cx) },
				OnLongPress: func() { app.VoiceOverlayOpen.Set(true) },
				Style:       core.Style{Transition: motion.Feedback, Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
				StyleFunc: func() core.Style {
					if recording() {
						return core.Style{Background: colors.Hover()}
					}
					return core.Style{Hover: &core.Style{Background: colors.Hover()}}
				},
				Children: []core.Node{
					core.Icon{
						SVGFunc: func() *core.SVG {
							if recording() {
								return lucide.MicOff()
							}
							return lucide.Mic()
						},
						Style: core.Style{Width: core.Pt(15), Height: core.Pt(15)},
						StyleFunc: func() core.Style {
							if recording() {
								return core.Style{Color: colors.Accent()}
							}
							return core.Style{Color: colors.Text()}
						},
					},
				},
			},
			composerSendMenu(cx, app),
		},
	}
}

func toolIcon(d *protocol.ToolCallDetail) func() *core.SVG {
	if d == nil {
		return lucide.Wrench
	}
	switch d.Type {
	case protocol.ToolDetailShell:
		return lucide.SquareTerminal
	case protocol.ToolDetailRead:
		return lucide.Eye
	case protocol.ToolDetailEdit, protocol.ToolDetailWrite:
		return lucide.Pencil
	case protocol.ToolDetailSearch:
		return lucide.Search
	case protocol.ToolDetailFetch:
		return lucide.Globe
	case protocol.ToolDetailSubAgent:
		return lucide.Bot
	default:
		return lucide.Wrench
	}
}

func toolSummary(d *protocol.ToolCallDetail) string {
	if d == nil {
		return ""
	}
	if d.Command != "" {
		return d.Command
	}
	if d.FilePath != "" {
		return d.FilePath
	}
	if d.Query != "" {
		return d.Query
	}
	if d.URL != "" {
		return d.URL
	}
	return d.Description
}

var fileLinkRe = regexp.MustCompile("`([A-Za-z0-9_./-]+\\.(?:go|ts|tsx|js|jsx|py|rs|md|yaml|yml|json|toml|sh|css|html|sql)(?::\\d+(?::\\d+)?)?)`")

func extractFileLinkTokens(text string) []string {
	matches := fileLinkRe.FindAllStringSubmatch(text, 8)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		tok := m[1]
		if !seen[tok] && !strings.HasPrefix(tok, "http") {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	return out
}

func nonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
