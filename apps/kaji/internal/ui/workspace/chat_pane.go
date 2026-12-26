package workspace

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatPane renders the transcript. On desktop the workspace keeps its conversation and tabs mounted while switching documents.
func chatPane(cx *core.Scope, app *state.AppState, conversation *sessionConversation) core.Node {
	colors := ui.ColorsOf(cx)
	dropActive := core.NewSignal(cx, false)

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
							theme.Icon(lucide.Upload, 28, colors.Accent),
							theme.Textf(func() string { return locales.ChatDropFilesTitle(cx) }, 15, ui.Semibold, colors.Text),
							theme.Textf(func() string { return locales.ChatDropFilesHint(cx) }, 12.5, ui.Regular, colors.Muted),
						},
					}
				},
			},
			// Child sessions link back to their parent and can detach; the parent's subagents live in the composer track.
			subagentParentCallout(cx, app),
			sessionFolderCallout(cx, app),

			// Conversation viewport
			conversation.Viewport(cx, "session-conversation", app.Chat.ColumnWidth(760), func(cx *core.Scope) core.Node { return emptyChatState(cx, app) }, func() bool { return true }),

			// Where the session stands, for a user who comes back to it
			sessionRecap(cx, app),

			// Review findings of a session under review
			reviewRunBar(cx, app),
		},
	}
}

// ComposerDock is the dock at the bottom of the workspace: the attention slot while slotShown, the tray of what goes on without the user, and the selected session's composer, over conv's transcript when it stands over one (nil for none). A sent draft denies the permission on show in the slot with the draft as the reason, as its placeholder says. room is the height of the column it closes.
func ComposerDock(cx *core.Scope, app *state.AppState, conv *chat.ConversationState, writing, slotShown func() bool, room func() core.Points) core.Node {
	timeline := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if id := app.SelectedSessionID.Get(); id != "" {
			return app.TimelineSignal(id).Get()
		}
		return nil
	}, nil)
	isRunning := func() bool {
		ag := app.SelectedSession()
		return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
	}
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
	focusJoinedDraft(cx, app, state.ChatPaneMain, editor, app.ComposerDraft.Get)
	// What the user types while nothing has the keyboard, as after a click on the transcript, goes to the composer, whichever pane is open beside it. Only Review has letters for keys of its own (j, k, n, p) while nothing has the keyboard, which would swallow a part of what is typed.
	cx.Effect(func() {
		if app.ActivePane.Get() != state.PaneDiff && (app.FocusedChatPane.Get() != state.ChatPaneSplit || !app.SessionSplitVisible()) {
			cx.FocusOnTyping(editor)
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
	cx.Cleanup(app.EndDictation)
	large := NewLargeEditor(cx, app.ComposerDraft.Get, app.SelectedSessionID.Get)
	large.In(room)
	mentions, triggers := composerTriggers(cx, app)
	// "#" lists the forge's items, which a list asks for once per query, so they load when the composer takes the focus over a checkout with a forge, again once they are a minute old, rather than on each keystroke.
	cx.Effect(func() {
		if composerFocused.Get() && app.CurrentForge() != nil {
			app.EnsureForgeItems()
		}
	})
	// "/" also lists the board cards to run while a session is on screen: the project's boards load the first time the composer takes the focus, as loading them creates the default board, and board.changed events keep them current after that.
	cx.Effect(func() {
		if !composerFocused.Get() || app.SelectedSessionID.Get() == "" || app.SelectedWorkspaceID.Get() == "" {
			return
		}
		cx.Untrack(func() {
			if ws := app.SelectedWorkspace(); ws != nil && ws.ProjectID != "" && app.Boards.Boards(ws.ProjectID) == nil {
				app.Boards.Load(ws.ProjectID)
			}
		})
	})
	placeholder := func() string {
		if app.Slot.DeniesOnSend() {
			return locales.AttentionDenyPlaceholder(cx)
		}
		if isRunning() {
			return runningPlaceholder(cx, app, app.SelectedSession().Provider)
		}
		return locales.ComposerPlaceholder(cx)
	}
	return core.View{
		OnLayout: large.Dock,
		Style: core.Style{
			Padding:    core.Edges{Top: 6, Right: 12, Bottom: 12, Left: 12},
			FlexShrink: core.NoShrink,
			AlignItems: core.AlignCenter,
			Gap:        6,
		},
		Children: []core.Node{
			core.Show{When: slotShown, Then: func(cx *core.Scope) core.Node { return AttentionSlot(cx, app) }},
			composerTray(cx, app, timeline.Get),
			composerDropTarget(cx, app, core.View{
				StyleFunc: func() core.Style {
					if !writing() || app.ActivePane.Get() == state.PaneDesign {
						return core.Style{Display: core.DisplayNone}
					}
					return core.Style{}
				},
				Style: core.Style{Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(760)},
				// Focus anywhere in the composer, its accessories included, makes this the focused chat pane; the composer's own keys, Up and Down recall over an empty or recalled draft among them, follow its editor's focus.
				OnFocusIn: func() { app.FocusedChatPane.Set(state.ChatPaneMain) },
				Children: []core.Node{
					queueRecovery(cx, app, app.SelectedSessionID.Get),
					messageEditing(cx, app, app.SelectedSessionID.Get),
					chatRecipient(cx, app, app.SelectedSessionID.Get, "main"),
					promptImprovement{app, state.ChatPaneMain}.line(cx),
					promptRecall(cx, app, timeline.GetUntracked, composerFocused.Get),
					core.Show{
						When: composerFocused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ComposerBindings(app, func(id string) { runComposerAction(app, id) })
						},
					},
					large.Escape(composerFocused.Get),
					chat.Composer{
						TestID:             "session-composer",
						Ref:                editor,
						OnFocus:            func() { composerFocused.Set(true) },
						OnBlur:             func() { composerFocused.Set(false) },
						OnPaste:            app.AttachPasted,
						State:              conv,
						Draft:              app.ComposerDraft.Get,
						OnDraftChange:      large.Typed(app.UpdateComposerDraft),
						EditorHeight:       large.Height(cx),
						SubmitBehaviorFunc: large.ReturnKey(cx, app),
						LabelFunc:          func() string { return locales.ComposerPlaceholder(cx) },
						PlaceholderFunc:    placeholder,
						SendLabelFunc:      func() string { return locales.SessionSend(cx) },
						StopLabelFunc:      func() string { return locales.SessionStop(cx) },
						Running:            isRunning,
						SendDisabled:       func() bool { return app.SelectedSessionMoved() || len(app.Chat.Uploads()) > 0 },
						OnSend: func() {
							if draft := app.ComposerDraft.GetUntracked(); !app.Slot.DenyWithReason(draft) {
								app.SendPrompt(draft)
							}
						},
						OnStop:         app.StopActiveSession,
						HasAttachments: func() bool { return len(app.PendingAttachments.Get()) > 0 || len(app.Chat.Uploads()) > 0 },
						Attachments: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Padding: core.Symmetric(4, 8)},
								Children: []core.Node{
									// Files of one name have one path in every workspace, so the key says whose draft the picture is in.
									core.Each(app.PendingAttachments.Get, func(a protocol.SessionAttachment) string {
										return app.Chat.ActiveDraftKey() + " " + state.AttachmentKey(a)
									},
										func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
											cwd := ""
											if ws := core.Untracked(cx, app.SelectedWorkspace); ws != nil {
												cwd = ws.Cwd
											}
											return ComposerAttachmentChip(cx, app, cwd, item(), func() { app.MarkUpComposerPicture(item()) }, func() { app.RemovePendingAttachment(item()) })
										}),
									uploadChips(app, app.Chat.Uploads),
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
							return core.Group{large.Button(cx, "composer-large", editor), composerTrailing(cx, app)}
						},
					},
				},
			}),
		},
	}
}

// promptRecall has Up and Down go through the prompts already sent from an empty composer while it holds the focus.
func promptRecall(cx *core.Scope, app *state.AppState, timeline func() []protocol.TimelineRow, focused func() bool) core.Node {
	var recall chatview.Recall
	cx.Effect(func() {
		app.SelectedSessionID.Get()
		recall.Reset()
	})
	key := func(up bool) {
		text, ok := recall.Key(up, app.ComposerDraft.GetUntracked(), func() []string { return chatview.SentMessages(timeline()) })
		if ok {
			app.ComposerDraft.Set(text)
		}
	}
	return core.Show{
		When: func() bool { return focused() && recall.Active(app.ComposerDraft.Get()) },
		Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() { key(true) })
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways}, func() { key(false) })
			return core.View{}
		},
	}
}

// demoPrompt is an example that drives one of the demo provider's scripted turns.
type demoPrompt struct {
	label  func() string
	prompt string
}

func demoPrompts(cx *core.Scope) []demoPrompt {
	return []demoPrompt{
		{func() string { return locales.ChatDemoPromptInspect(cx) }, "Inspect the files in this workspace and summarize the architecture."},
		{func() string { return locales.ChatDemoPromptDiff(cx) }, "Review the current git changes and call out any risks or missing tests."},
		{func() string { return locales.ChatDemoPromptPermission(cx) }, "Run shell verification check with permission."},
	}
}

func emptyChatState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	// The example prompts drive the demo provider's scripted turns, so only a demo agent offers them; any other session offers the latest saved prompts.
	demo := func() bool {
		if a := app.SelectedSession(); a != nil {
			return a.Provider == "demo"
		}
		return app.ComposerProvider.Get() == "demo"
	}
	examples := demoPrompts(cx)
	exampleChips := make([]core.Node, 0, len(examples))
	for i, ex := range examples {
		e := ex
		exampleChips = append(exampleChips, motion.Action{
			Icon:     []func() *core.SVG{lucide.FolderOpen, lucide.GitBranch, lucide.KeyRound}[i],
			TextFunc: e.label,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			OnPress:  func() { app.SendPrompt(e.prompt) },
		})
	}
	chipRow := core.Style{Gap: 10, Margin: core.Edges{Top: 10}, MinWidth: core.Pt(208)}
	return core.View{
		Style: core.Style{
			Padding:        core.Symmetric(48, 24),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            10,
		},
		Children: []core.Node{
			motion.Miniature("commission", 140, 108),
			theme.Textf(func() string { return locales.SessionNoMessages(cx) }, 16, ui.Medium, colors.Text),
			theme.Textf(func() string { return locales.SessionNoMessagesHint(cx) }, 13, ui.Regular, colors.Muted),
			core.Show{
				When: demo,
				Then: func(cx *core.Scope) core.Node { return core.View{Style: chipRow, Children: exampleChips} },
				Else: func(cx *core.Scope) core.Node {
					return core.View{Style: chipRow, Children: []core.Node{
						core.Each(func() []protocol.SavedPrompt { return app.Prompts.Recent(3) }, func(sp protocol.SavedPrompt) string { return sp.Name },
							func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
								return motion.Action{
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

// sentPicture is a picture a sent message of session sessionID carries, small enough to keep the conversation in view. Pressing it shows the whole picture.
func sentPicture(cx *core.Scope, app *state.AppState, sessionID string, att protocol.SessionAttachment) core.Node {
	return motion.Button{
		TestID:    "sent-picture",
		LabelFunc: func() string { return pictureName(cx, att) },
		OnPress:   func(core.PressEvent) { openSentPicture(app, sessionID, att) },
		Style:     core.Style{CornerRadius: 8, Overflow: core.Hidden, FlexShrink: core.NoShrink},
		Children:  []core.Node{HostImage(cx, app, att, core.Style{Width: core.Pt(120), Height: core.Pt(80)}, core.Cover)},
	}
}

// openSentPicture shows a picture of a message large, with the other pictures of its session.
func openSentPicture(app *state.AppState, sessionID string, att protocol.SessionAttachment) {
	app.OpenConversationPicture(sessionID, state.AttachedPicture(att, app.PictureDirectory(sessionID)))
}

func timelineRowNode(cx *core.Scope, app *state.AppState, sessionID func() string, itemFn func() protocol.TimelineRow, conv *chat.ConversationState, promptRefs map[int64]*core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	row := itemFn()
	if row.Item.Limit != nil {
		return turnLimitRow(cx, itemFn)
	}
	if r := row.Item.Retry; r != nil {
		return turnRetryNotice(cx, *r)
	}
	if row.Item.Handover != nil {
		return modelHandoverRow(cx, app, row.Item)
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
		promptText := core.NewMemo(cx, func() string { return itemFn().Item.Text })
		hasAttachments := core.NewMemo(cx, func() bool { return len(itemFn().Item.Attachments) > 0 }).Get
		actions, hovered := sentActions(cx, app, sessionID, itemFn), core.NewSignal(cx, false)
		message := chat.Message{
			Outgoing: true,
			Children: []core.Node{
				sentHead(cx, itemFn, actions, hovered.Get),
				core.View{
					Style: core.Style{MinWidth: core.Pt(0), MaxWidth: core.Pt(540), Margin: core.Edges{Top: 5}, Padding: core.Symmetric(10, 14), Gap: 7, CornerRadius: 14, Borders: core.Edges{Right: 3}},
					StyleFunc: func() core.Style {
						colors := ui.ColorsOf(cx)
						return core.Style{Background: ui.Alpha(colors.Accent(), .12), BorderColors: core.EdgeColors{Right: colors.Accent()}, Color: colors.Text()}
					},
					Children: []core.Node{
						// A TextView, not a Text, so the transcript's find reaches prompts; the prompt shows as written.
						core.Show{
							When: func() bool { return promptText.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return ui.TextView{
									DocumentFunc: func() textview.Document { return plainDocument(promptText.Get()) },
									Selectable:   true,
									Styles:       textview.Styles{textview.PartParagraph: core.Style{FontSize: 14}},
								}
							},
						},
						core.Show{
							When: hasAttachments,
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 6}},
									Children: []core.Node{
										core.Each(func() []protocol.SessionAttachment { return itemFn().Item.Attachments },
											func(a protocol.SessionAttachment) string { return state.AttachmentKey(a) + a.Name },
											func(cx *core.Scope, aFn func() protocol.SessionAttachment, _ func() int) core.Node {
												att := aFn()
												if att.Type == protocol.AttachmentSessionRef {
													return motion.Action{
														Text:    state.ContextAttachmentLabel(att),
														Icon:    contextAttachmentIcon(att),
														Variant: ui.ButtonOutline,
														Size:    ui.SizeSmall,
														OnPress: func() {
															app.OpenSessionDeepLink(app.SessionRefChipLink(att.Path))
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
													return motion.Action{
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
												if state.IsPicture(att) {
													return sentPicture(cx, app, core.Untracked(cx, sessionID), att)
												}
												return motion.Action{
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
		menu := make([]core.Node, 0, len(actions))
		for _, a := range actions {
			menu = append(menu, a.menuItem(cx, "message-"))
		}
		return core.View{Ref: ref, TestID: "user-message", OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) }, OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) }, Children: []core.Node{ui.ContextMenu{Trigger: message, Children: menu}}}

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
			Label:   func() string { return locales.SessionReasoning(cx) },
			Summary: func() string { return locales.SessionReasoning(cx) },
		}

	case protocol.TimelineAssistantMessage:
		always := func() bool { return true }
		return replyNode(cx, app, sessionID, itemFn, always, always)

	case protocol.TimelineToolCall:
		if e, ok := chatview.EventOf(row); ok && eventText(cx, app, row, e) != "" {
			return eventRow(cx, app, sessionID, itemFn, conv)
		}
		key := core.NewMemo(cx, func() string {
			return app.ActiveHostID.Get() + "/" + sessionID() + "/r:" + strconv.FormatInt(itemFn().Sequence, 10)
		}).Get
		hasOut := core.NewMemo(cx, func() bool { return hasToolOutput(itemFn().Item.Detail) }).Get
		output := func() string { return toolOutput(itemFn().Item.Detail) }
		expanded := core.NewMemo(cx, func() bool { return app.Chat.Disclosure.Get()[key()] && hasOut() }).Get
		toolName := core.NewMemo(cx, func() string { return itemFn().Item.ToolName }).Get
		toolSum := core.NewMemo(cx, func() string { return toolSummary(itemFn().Item.Detail) }).Get
		subagentID := core.NewMemo(cx, func() string { return providerSubagentFor(app, itemFn()) }).Get
		toggle := func(core.PressEvent) {
			if !core.Untracked(cx, hasOut) {
				return
			}
			next := !core.Untracked(cx, expanded)
			setDisclosure(app, core.Untracked(cx, key), next)
			if next {
				pinTurn(app, core.Untracked(cx, sessionID), core.Untracked(cx, itemFn).Sequence)
				conv.StopFollowing()
			}
		}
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
					LabelFunc: func() string {
						if status := theme.ToolStatusLabel(cx, itemFn().Item); status != "" {
							return toolName() + ", " + status
						}
						return toolName()
					},
					OnPress: toggle,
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
								theme.Icon(toolIcon(row.Item.Detail), 14, colors.Muted),
								core.Text{
									ContentFunc: toolName,
									Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
								core.Text{
									ContentFunc: toolSum,
									MaxLines:    1,
									Style:       core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
								},
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
							Children: []core.Node{
								theme.ToolStatusMark(cx, func() protocol.TimelineItem { return itemFn().Item }),
								core.Show{
									When: func() bool { return subagentID() != "" },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											TestID:    "tool-open-subagent",
											Icon:      lucide.Workflow,
											Size:      22,
											LabelFunc: func() string { return locales.ToolOpenSubagent(cx) },
											OnPress: func() {
												r := itemFn()
												if id := providerSubagentFor(app, r); id != "" {
													app.OpenSubagentTranscript(r.SessionID, id)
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
					When: expanded,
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
								selectableToolLog(cx, app, output, func() bool { return itemFn().Item.ToolStatus == protocol.ToolCallRunning }, conv),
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
								theme.IconOf(func() *core.SVG {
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
		if target := state.RepairSetting(timelineErrorText(cx, itemFn().Item)+" "+timelineErrorDetail(cx, itemFn().Item), ""); target != "" {
			message = append(message, motion.Action{TestID: "chat-repair", TextFunc: func() string { return locales.TaskRepair(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonGhost, OnPress: func() { app.OpenSetting(target) }})
		}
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
				theme.Icon(lucide.CircleAlert, 15, func() core.Color { return theme.StatusDanger(cx.Dark()) }),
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

	case protocol.TimelineTurnInterrupted:
		return TurnInterruptedRow(cx, itemFn)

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

// composerAccessories are the composer's left controls: attach files, and the session configuration chip.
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
			composerConfigMenu(cx, app, nil),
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
					if app.Speech.Phase.Get() == state.VoicePhasePreparing {
						return locales.ActionCancel(cx)
					}
					if recording() {
						return locales.ComposerVoiceStop(cx)
					}
					return locales.ComposerVoice(cx)
				},
				Selected: recording,
				Tooltip: theme.Textf(func() string {
					if status := app.Speech.LocalStatus.Get(); status != "" {
						return status
					}
					return locales.ComposerMicHint(cx)
				}, 12, ui.Regular, colors.Text),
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

// hasToolOutput reports whether toolOutput(d) would return a non-empty string without allocating or joining output buffers.
func hasToolOutput(d *protocol.ToolCallDetail) bool {
	if d == nil {
		return false
	}
	return d.Command != "" || d.OldString != "" || d.NewString != "" || d.Output != "" || d.ExitCode != nil || d.Content != ""
}

// toolOutput is what a tool call was given and what came of it, "" when it left nothing.
func toolOutput(d *protocol.ToolCallDetail) string {
	if d == nil {
		return ""
	}
	hasDiff := d.OldString != "" || d.NewString != ""
	n := 0
	if d.Command != "" {
		n += 2 + len(d.Command) + 1
	}
	if hasDiff {
		if d.FilePath != "" {
			n += 4 + len(d.FilePath) + 1
		}
		if d.OldString != "" {
			n += 2 + len(d.OldString) + 1
		}
		if d.NewString != "" {
			n += 2 + len(d.NewString) + 1
		}
	}
	if d.Output != "" {
		n += len(d.Output) + 1
	}
	if d.ExitCode != nil {
		n += 18
	}
	if n == 0 {
		return d.Content
	}
	// Fast path when only Output is present (avoid copying large tool outputs).
	if d.Command == "" && !hasDiff && d.ExitCode == nil {
		return d.Output
	}
	var b strings.Builder
	b.Grow(n)
	writePart := func(prefix, text string) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(prefix)
		b.WriteString(text)
	}
	if d.Command != "" {
		writePart("$ ", d.Command)
	}
	if hasDiff {
		if d.FilePath != "" {
			writePart("--- ", d.FilePath)
		}
		if d.OldString != "" {
			writePart("- ", d.OldString)
		}
		if d.NewString != "" {
			writePart("+ ", d.NewString)
		}
	}
	if d.Output != "" {
		writePart("", d.Output)
	}
	if d.ExitCode != nil {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		var numBuf [24]byte
		b.WriteString("[exit ")
		b.Write(strconv.AppendInt(numBuf[:0], int64(*d.ExitCode), 10))
		b.WriteByte(']')
	}
	return b.String()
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

var fileLinkPathByteTable = [256]bool{
	'-': true, '.': true, '/': true, '_': true,
	'0': true, '1': true, '2': true, '3': true, '4': true, '5': true, '6': true, '7': true, '8': true, '9': true,
	'A': true, 'B': true, 'C': true, 'D': true, 'E': true, 'F': true, 'G': true, 'H': true, 'I': true, 'J': true,
	'K': true, 'L': true, 'M': true, 'N': true, 'O': true, 'P': true, 'Q': true, 'R': true, 'S': true, 'T': true,
	'U': true, 'V': true, 'W': true, 'X': true, 'Y': true, 'Z': true,
	'a': true, 'b': true, 'c': true, 'd': true, 'e': true, 'f': true, 'g': true, 'h': true, 'i': true, 'j': true,
	'k': true, 'l': true, 'm': true, 'n': true, 'o': true, 'p': true, 'q': true, 'r': true, 's': true, 't': true,
	'u': true, 'v': true, 'w': true, 'x': true, 'y': true, 'z': true,
}

func isFileLinkPathByte(b byte) bool { return fileLinkPathByteTable[b] }

func isFileLinkExt(ext string) bool {
	switch ext {
	case "go", "ts", "tsx", "js", "jsx", "py", "rs", "md", "yaml", "yml", "json", "toml", "sh", "css", "html", "sql",
		"c", "h", "cc", "cpp", "hpp", "cs", "m", "mm", "swift", "kt", "kts", "java", "rb", "php", "lua", "dart", "vue", "svelte", "scss", "proto", "xml", "txt":
		return true
	}
	return false
}

func isValidFileLinkToken(tok string) bool {
	if len(tok) < 4 {
		return false
	}
	file := tok
	// Skip scanning for a line/range suffix if the trailing byte is not a digit.
	if last := tok[len(tok)-1]; last >= '0' && last <= '9' {
		file, _ = chatview.SplitPlace(tok)
	}
	dot := strings.LastIndexByte(file, '.')
	if dot <= 0 || !isFileLinkExt(file[dot+1:]) {
		return false
	}
	for i := 0; i < dot; i++ {
		if !isFileLinkPathByte(file[i]) {
			return false
		}
	}
	return true
}

func extractFileLinkTokens(text string) []string {
	if len(text) < 6 {
		return nil
	}
	pos := strings.IndexByte(text, '`')
	if pos < 0 {
		return nil
	}
	var buf [8]string
	n := 0
	rawMatches := 0
	for pos < len(text) && rawMatches < 8 {
		next := strings.IndexByte(text[pos+1:], '`')
		if next < 0 {
			break
		}
		closeIdx := pos + 1 + next
		tok := text[pos+1 : closeIdx]
		if isValidFileLinkToken(tok) {
			rawMatches++
			if !strings.HasPrefix(tok, "http") {
				dup := false
				for i := 0; i < n; i++ {
					if buf[i] == tok {
						dup = true
						break
					}
				}
				if !dup {
					buf[n] = tok
					n++
				}
			}
			// Resume search after the closing backtick (matching FindAllStringSubmatch non-overlapping consumption).
			rem := strings.IndexByte(text[closeIdx+1:], '`')
			if rem < 0 {
				break
			}
			pos = closeIdx + 1 + rem
			continue
		}
		// Closing backtick could be the opening backtick of the next span.
		pos = closeIdx
	}
	if n == 0 {
		return nil
	}
	out := make([]string, n)
	copy(out, buf[:n])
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
