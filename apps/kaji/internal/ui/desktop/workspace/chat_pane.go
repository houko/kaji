package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatPane renders the transcript. On desktop the workspace keeps its conversation and tabs mounted while switching documents.
func chatPane(cx *core.Scope, app *state.AppState, conversation *workspace.SessionConversation) core.Node {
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
	workspace.FocusJoinedDraft(cx, app, state.ChatPaneMain, editor, app.ComposerDraft.Get)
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
	large := workspace.NewLargeEditor(cx, app.ComposerDraft.Get, app.SelectedSessionID.Get)
	large.In(room)
	mentions, triggers := workspace.ComposerTriggers(cx, app)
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
					workspace.PromptImprovement{App: app, Pane: state.ChatPaneMain}.Line(cx),
					promptRecall(cx, app, timeline.GetUntracked, composerFocused.Get),
					suggestedReplies(cx, app, composerFocused.Get),
					core.Show{
						When: composerFocused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ComposerBindings(app, func(id string) { workspace.RunComposerAction(app, id) })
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
											return workspace.ComposerAttachmentChip(cx, app, cwd, item(), func() { app.MarkUpComposerPicture(item()) }, func() { app.RemovePendingAttachment(item()) })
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

func emptyChatState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	// The example prompts drive the demo provider's scripted turns, so only a demo agent offers them; any other session offers the latest saved prompts.
	demo := func() bool {
		if a := app.SelectedSession(); a != nil {
			return a.Provider == "demo"
		}
		return app.ComposerProvider.Get() == "demo"
	}
	examples := workspace.DemoPrompts(cx)
	exampleChips := make([]core.Node, 0, len(examples))
	for i, ex := range examples {
		e := ex
		exampleChips = append(exampleChips, motion.Action{
			Icon:     []func() *core.SVG{lucide.FolderOpen, lucide.GitBranch, lucide.KeyRound}[i],
			TextFunc: e.Label,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			OnPress:  func() { app.SendPrompt(e.Prompt) },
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
			workspace.ComposerConfigMenu(cx, app, nil),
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
