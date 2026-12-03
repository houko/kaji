package workspace

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/diagram"
	"github.com/nsgo-dev/nsgo/base/formula"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/internal/chatview"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// chatPane renders the Paseo agent conversation surface with multi-agent tabs,
// streaming Markdown/Mermaid/Math timeline, collapsible reasoning, tool cards,
// interactive permission prompts, and the full-featured composer.
func chatPane(cx *core.Scope, app *state.AppState, isCompact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	convState := chat.NewConversationState(cx)
	dropActive := core.NewSignal(cx, false)
	chatMoreOpen := core.NewSignal(cx, false)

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

	activeTimeline := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		agID := app.SelectedAgentID.Get()
		if agID == "" {
			return nil
		}
		return app.TimelineSignal(agID).Get()
	}, nil)

	timelineView := core.NewMemoFunc(cx, func() *state.TimelineView {
		agID := app.SelectedAgentID.Get()
		if agID == "" {
			return nil
		}
		return app.TimelineView(agID)
	}, nil)
	// rowRefs locate rendered rows so loading older history or jumping to a prompt can reveal one. chat.Conversation has no start-of-transcript callback or prepend anchor (https://github.com/nsgo-dev/nsgo/issues/2973).
	rowRefs := make(map[int64]*core.Ref)
	cx.Effect(func() {
		v := timelineView.Get()
		if v == nil {
			return
		}
		seq := v.RevealSeq.Get()
		if seq == 0 {
			return
		}
		// Reveal after the commit that mounts the rows the reveal targets.
		cx.Post(func() {
			if ref := rowRefs[seq]; ref != nil {
				ref.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart})
			}
			v.RevealSeq.Set(0)
		})
	})

	isRunning := func() bool {
		ag := app.SelectedAgent()
		return ag != nil && (ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing)
	}
	// Search().Open/Close skip the focus return that Mod+F gets; ConversationState does not export it (https://github.com/nsgo-dev/nsgo/issues/2974).
	toggleFind := func() {
		if convState.SearchOpen() {
			convState.Search().Close()
		} else {
			convState.Search().Open()
		}
	}

	// Turns the reader opened, by agent and prompt sequence.
	expandedTurns := core.NewSignalFunc(cx, map[string]bool{}, nil)
	turnKey := func(agentID string, seq int64) string { return agentID + ":" + strconv.FormatInt(seq, 10) }
	toggleTurn := func(seq int64) {
		k := turnKey(app.SelectedAgentID.GetUntracked(), seq)
		expandedTurns.Update(func(m map[string]bool) map[string]bool {
			next := make(map[string]bool, len(m)+1)
			for key, v := range m {
				next[key] = v
			}
			next[k] = !m[k]
			return next
		})
	}
	projected := core.NewMemoFunc(cx, func() []chatview.Entry {
		agID := app.SelectedAgentID.Get()
		open := expandedTurns.Get()
		// Find reaches folded turns: while it has a query every turn shows its rows.
		searching := convState.SearchOpen() && convState.Search().Query() != ""
		return chatview.Project(activeTimeline.Get(), chatview.ParseDisplay(app.Chat.Display.Get()), isRunning(), func(seq int64) bool {
			return searching || open[turnKey(agID, seq)]
		})
	}, nil)
	prompts := core.NewMemoFunc(cx, func() []protocol.TimelineRow { return chatview.Prompts(activeTimeline.Get()) }, nil)
	// The user messages on screen, by sequence, for the outline rail to scroll to.
	promptRefs := map[int64]*core.Ref{}
	jumpToPrompt := func(seq int64) {
		if ref := promptRefs[seq]; ref != nil {
			ref.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart, Animated: true, Margin: core.Edges{Top: 12}})
		}
	}

	// Composer prompt recall (Up/Down from an empty composer through the prompts already sent).
	var recall chatview.Recall
	composerFocused := core.NewSignal(cx, false)
	cx.Effect(func() {
		app.SelectedAgentID.Get()
		recall.Reset()
	})
	recallKey := func(up bool) {
		text, ok := recall.Key(up, app.ComposerDraft.GetUntracked(), func() []string {
			return chatview.SentMessages(activeTimeline.GetUntracked())
		})
		if ok {
			app.ComposerDraft.Set(text)
		}
	}

	isActivelyWorking := func() bool {
		ag := app.SelectedAgent()
		if ag == nil {
			return false
		}
		if ag.Status != protocol.AgentStatusRunning && ag.Status != protocol.AgentStatusInitializing {
			return false
		}
		return len(ag.PendingPermissions) == 0 && len(ag.PendingQuestions) == 0
	}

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
				app.NotifyInfo(fmt.Sprintf("Attached %d file(s)", attached))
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
			// Sub-header: agent selector pills + New Agent / Fork / Rewind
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
											pill := base.Button{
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
													core.Show{
														When: func() bool { return len(app.AgentPRRefsFor(item().ID)) > 0 },
														Then: func(cx *core.Scope) core.Node { return agentPRBadge(cx, app, item().ID) },
													},
												},
											}
											return ui.ContextMenu{
												Trigger: pill,
												Children: []core.Node{
													ui.MenuItem{
														TestID:   "agent-tab-move-" + item().ID,
														Icon:     lucide.ArrowRightLeft,
														TextFunc: func() string { return locales.AgentMoveAction(cx) },
														OnSelect: func() { app.AgentMove.Open(item().ID, "", "") },
													},
													ui.MenuItem{
														TestID:   "agent-tab-copy-link-" + item().ID,
														Icon:     lucide.Link,
														TextFunc: func() string { return locales.ComposerCopyAgentLink(cx) },
														OnSelect: func() { app.CopyAgentLink(item().ID) },
													},
													ui.MenuItem{
														TestID:   "agent-tab-archive-" + item().ID,
														Icon:     lucide.Archive,
														TextFunc: func() string { return locales.AgentArchive(cx) },
														OnSelect: func() { app.ArchiveAgent(item().ID) },
													},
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
									ui.IconButton{
										TestID:    "btn-new-agent",
										Icon:      lucide.Plus,
										Size:      24,
										LabelFunc: func() string { return locales.AgentNew(cx) },
										OnPress:   app.StartNewAgentDraft,
									},
								},
							},
						},
					},
					core.Show{
						When: func() bool { return app.SelectedAgent() != nil },
						Then: func(cx *core.Scope) core.Node {
							exportChat := func() {
								app.ExportActiveConversation(func(md string) {
									if md == "" {
										app.NotifyError("No conversation to export")
										return
									}
									cx.SetClipboard(md)
									app.NotifyInfo(locales.ChatExportedToast(cx))
								})
							}
							archiveAgent := func() {
								if ag := app.SelectedAgent(); ag != nil {
									app.ArchiveAgent(ag.ID)
								}
							}
							copyAgentLink := func() {
								if ag := app.SelectedAgent(); ag != nil {
									app.CopyAgentLink(ag.ID)
								}
							}
							forkAgent := func() {
								if ag := app.SelectedAgent(); ag != nil {
									app.ForkAgent(ag.ID, 0)
								}
							}
							rewindAgent := func() {
								rows := activeTimeline.GetUntracked()
								for i := len(rows) - 1; i >= 0; i-- {
									if rows[i].Item.Type == protocol.TimelineUserMessage {
										rCopy := rows[i]
										app.RewindTargetRow.Set(&rCopy)
										return
									}
								}
								if len(rows) > 0 {
									rCopy := rows[len(rows)-1]
									app.RewindTargetRow.Set(&rCopy)
								}
							}
							return core.Show{
								When: func() bool { return isCompact != nil && isCompact() },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
										Children: []core.Node{
											ui.IconButton{
												TestID:    "btn-chat-find",
												Icon:      lucide.FileSearch,
												Size:      28,
												Selected:  convState.SearchOpen,
												LabelFunc: func() string { return locales.ChatFindPlaceholder(cx) },
												OnPress:   toggleFind,
											},
											ui.IconButton{
												TestID:    "btn-rewind-agent",
												Icon:      lucide.RotateCcw,
												Size:      28,
												LabelFunc: func() string { return locales.AgentRewind(cx) },
												OnPress:   rewindAgent,
											},
											ui.Menu{
												TestID:       "btn-chat-more-actions",
												Open:         chatMoreOpen.Get,
												OnOpenChange: func(open bool, _ base.Reason) { chatMoreOpen.Set(open) },
												Presentation: base.PresentSheet,
												Trigger: ui.Button{
													TestID:  "btn-chat-more-trigger",
													Icon:    lucide.Ellipsis,
													Variant: ui.ButtonGhost,
													Size:    ui.SizeSmall,
												},
												Children: []core.Node{
													ui.MenuItem{
														TestID:   "btn-context-window-details",
														Icon:     lucide.Gauge,
														TextFunc: func() string { return locales.ContextWindowTitle(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); app.ContextWindowOpen.Set(true) },
													},
													ui.MenuItem{
														TestID:   "btn-search-chats",
														Icon:     lucide.Search,
														TextFunc: func() string { return locales.SearchChatsTitle(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); app.ChatSearchOpen.Set(true) },
													},
													ui.MenuItem{
														TestID:   "btn-export-chat",
														Icon:     lucide.Download,
														TextFunc: func() string { return locales.ChatExportMarkdown(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); exportChat() },
													},
													ui.MenuItem{
														TestID:   "btn-import-session",
														Icon:     lucide.ClockFading,
														TextFunc: func() string { return locales.ImportSessionTitle(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); app.ImportSessionOpen.Set(true) },
													},
													ui.MenuItem{
														TestID:   "btn-side-chat",
														Icon:     lucide.MessageSquarePlus,
														TextFunc: func() string { return locales.SideChatAsk(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); app.AskInSideChat() },
													},
													ui.MenuItem{
														TestID:   "btn-fork-agent",
														Icon:     lucide.GitFork,
														TextFunc: func() string { return locales.AgentFork(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); forkAgent() },
													},
													ui.MenuItem{
														TestID:   "btn-move-agent",
														Icon:     lucide.ArrowRightLeft,
														TextFunc: func() string { return locales.AgentMoveAction(cx) },
														OnSelect: func() {
															chatMoreOpen.Set(false)
															if ag := app.SelectedAgent(); ag != nil {
																app.AgentMove.Open(ag.ID, "", "")
															}
														},
													},
													ui.MenuItem{
														TestID:   "btn-copy-agent-link",
														Icon:     lucide.Link,
														TextFunc: func() string { return locales.ComposerCopyAgentLink(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); copyAgentLink() },
													},
													ui.MenuItem{
														TestID:   "btn-archive-agent",
														Icon:     lucide.Archive,
														TextFunc: func() string { return locales.AgentArchive(cx) },
														OnSelect: func() { chatMoreOpen.Set(false); archiveAgent() },
													},
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
										Children: []core.Node{
											ui.IconButton{
												TestID:    "btn-context-window-details",
												Icon:      lucide.Gauge,
												Size:      26,
												LabelFunc: func() string { return locales.ContextWindowTitle(cx) },
												OnPress:   func() { app.ContextWindowOpen.Set(true) },
											},
											ui.IconButton{
												TestID:    "btn-chat-find",
												Icon:      lucide.FileSearch,
												Size:      26,
												Selected:  convState.SearchOpen,
												LabelFunc: func() string { return locales.ChatFindPlaceholder(cx) },
												OnPress:   toggleFind,
											},
											timelinePromptsMenu(cx, app, timelineView.Get),
											ui.IconButton{
												TestID:    "btn-export-chat",
												Icon:      lucide.Download,
												Size:      26,
												LabelFunc: func() string { return locales.ChatExportMarkdown(cx) },
												OnPress:   exportChat,
											},
											ui.IconButton{
												TestID:  "btn-search-chats",
												Icon:    lucide.Search,
												Size:    26,
												Label:   "Search conversations (Cmd+Shift+F)",
												OnPress: func() { app.ChatSearchOpen.Set(true) },
											},
											ui.IconButton{
												TestID:    "btn-import-session",
												Icon:      lucide.ClockFading,
												Size:      26,
												LabelFunc: func() string { return locales.ImportSessionTitle(cx) },
												OnPress:   func() { app.ImportSessionOpen.Set(true) },
											},
											ui.IconButton{
												TestID:    "btn-side-chat",
												Icon:      lucide.MessageSquarePlus,
												Size:      26,
												LabelFunc: func() string { return locales.SideChatAsk(cx) },
												OnPress:   app.AskInSideChat,
											},
											ui.IconButton{
												TestID:    "btn-fork-agent",
												Icon:      lucide.GitFork,
												Size:      26,
												LabelFunc: func() string { return locales.AgentFork(cx) },
												OnPress:   forkAgent,
											},
											ui.IconButton{
												TestID:    "btn-rewind-agent",
												Icon:      lucide.RotateCcw,
												Size:      26,
												LabelFunc: func() string { return locales.AgentRewind(cx) },
												OnPress:   rewindAgent,
											},
											ui.IconButton{
												TestID:    "btn-copy-agent-link",
												Icon:      lucide.Link,
												Size:      26,
												LabelFunc: func() string { return locales.ComposerCopyAgentLink(cx) },
												OnPress:   copyAgentLink,
											},
											ui.IconButton{
												TestID:    "btn-archive-agent",
												Icon:      lucide.Archive,
												Size:      26,
												LabelFunc: func() string { return locales.AgentArchive(cx) },
												OnPress:   archiveAgent,
											},
										},
									}
								},
							}
						},
					},
				},
			},

			// Child agents link back to their parent and can detach; the parent's subagents live in the composer track.
			subagentParentCallout(cx, app),

			// Conversation viewport
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					chat.Conversation{
						TestID:       "agent-conversation",
						State:        convState,
						ContentWidth: 760,
						JumpLabel:    "Jump to latest",
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(activeTimeline.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return emptyChatState(cx, app)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 14, Padding: core.Symmetric(16, 16)},
										Children: []core.Node{
											timelineHistoryStart(cx, app, timelineView.Get),
											core.Each(projected.Get, func(e chatview.Entry) string { return e.Key },
												func(cx *core.Scope, item func() chatview.Entry, _ func() int) core.Node {
													// Every row an entry shows maps to the entry's ref, so loading older history or the prompts menu can reveal it.
													ref := &core.Ref{}
													var owned []int64
													release := func() {
														for _, seq := range owned {
															if rowRefs[seq] == ref {
																delete(rowRefs, seq)
															}
														}
														owned = nil
													}
													cx.Effect(func() {
														e := item()
														release()
														switch e.Kind {
														case chatview.EntryToolGroup:
															for _, r := range e.Calls {
																owned = append(owned, r.Sequence)
															}
														case chatview.EntryTurnSummary:
														default:
															owned = append(owned, e.Row.Sequence)
														}
														for _, seq := range owned {
															rowRefs[seq] = ref
														}
													})
													cx.Cleanup(release)
													var node core.Node
													switch item().Kind {
													case chatview.EntryToolGroup:
														node = toolGroupNode(cx, app, item, convState, promptRefs)
													case chatview.EntryTurnSummary:
														node = turnSummaryNode(cx, item, toggleTurn)
													default:
														row := timelineRowNode(cx, app, func() protocol.TimelineRow { return item().Row }, convState, promptRefs)
														node = core.Show{
															When: func() bool { return item().Nested },
															Then: func(cx *core.Scope) core.Node { return nestedRows(cx, row) },
															Else: func(cx *core.Scope) core.Node { return row },
														}
													}
													return core.View{Ref: ref, Children: []core.Node{node}}
												}),
											// Working indicator when agent is actively running (hidden while paused on permission/question prompts)
											core.Show{
												When: isActivelyWorking,
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 2)},
														Children: []core.Node{
															ui.Spinner{Size: 14},
															ui.Textf(func() string { return locales.AgentStatusRunning(cx) }, 12.5, ui.Regular, colors.Muted),
														},
													}
												},
											},
										},
									}
								},
							},
						},
					},
					timelineSyncStatus(cx, app, timelineView.Get),
					// Prompt outline rail (wide layouts only, as Paseo's web rail)
					core.Show{
						When: func() bool {
							return app.Chat.OutlineEnabled.Get() && (isCompact == nil || !isCompact()) && len(prompts.Get()) >= 2
						},
						Then: func(cx *core.Scope) core.Node { return chatOutlineRail(cx, prompts.Get, jumpToPrompt) },
					},
				},
			},

			// Interactive pending permission cards & structured question / plan approval cards
			pendingPermissionsBar(cx, app),
			pendingQuestionsBar(cx, app, composerFocused.Get),
			usageLimitBar(cx, app),
			agentMoveBar(cx, app),

			// Interactive Agent Queue drawer (Send Now / Remove per queued message)
			core.Show{
				When: func() bool {
					ag := app.SelectedAgent()
					return ag != nil && len(ag.QueuedMessages) > 0
				},
				Then: func(cx *core.Scope) core.Node {
					queued := func() []protocol.QueuedMessage {
						if ag := app.SelectedAgent(); ag != nil {
							return ag.QueuedMessages
						}
						return nil
					}
					return core.View{
						TestID: "agent-queue-drawer",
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
									ui.Icon(lucide.ListOrdered, 13, colors.Muted),
									ui.Textf(func() string {
										if ag := app.SelectedAgent(); ag != nil {
											return locales.ComposerQueuedCount(cx, len(ag.QueuedMessages))
										}
										return ""
									}, 12, ui.Medium, colors.Muted),
								},
							},
							core.Each(queued, func(q protocol.QueuedMessage) string { return q.ID },
								func(cx *core.Scope, item func() protocol.QueuedMessage, _ func() int) core.Node {
									q := item()
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.Text{
												Content:   q.Text,
												MaxLines:  1,
												Style:     core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
												StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
											},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
												Children: []core.Node{
													ui.Button{
														TestID:   "queue-edit",
														TextFunc: func() string { return locales.QueueEdit(cx) },
														Icon:     lucide.Pencil,
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress: func() {
															if ag := app.SelectedAgent(); ag != nil {
																app.EditQueuedMessage(ag.ID, q)
															}
														},
													},
													ui.Button{
														Text:    "Send now",
														Variant: ui.ButtonOutline,
														Size:    ui.SizeSmall,
														OnPress: func() {
															if ag := app.SelectedAgent(); ag != nil {
																app.SendQueuedMessageNow(ag.ID, q.ID)
															}
														},
													},
													ui.IconButton{
														Icon:  lucide.X,
														Size:  22,
														Label: "Remove queued message",
														OnPress: func() {
															if ag := app.SelectedAgent(); ag != nil {
																app.RemoveQueuedMessage(ag.ID, q.ID)
															}
														},
													},
												},
											},
										},
									}
								}),
						},
					}
				},
			},

			// Composer dock
			core.View{
				Style: core.Style{
					Padding:    core.Edges{Top: 6, Right: 12, Bottom: 12, Left: 12},
					FlexShrink: core.NoShrink,
					AlignItems: core.AlignCenter,
					Gap:        6,
				},
				Children: []core.Node{
					// Goal chip: the objective the daemon keeps the agent working toward
					goalChip(cx, app),
					// Composer tracks: latest task list, background work, and subagents
					composerTracks(cx, app, activeTimeline.Get),
					// Paseo-style floating diff stats pill (+N -M) right above composer when repo has changes
					core.Show{
						When: func() bool {
							st := app.CheckoutStatus.Get()
							return st != nil && (st.Additions > 0 || st.Deletions > 0 || st.Dirty)
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									base.Button{
										TestID: "composer-diff-pill",
										Label:  "View diff",
										OnPress: func(core.PressEvent) {
											app.ActivePane.Set(state.PaneDiff)
										},
										Style: core.Style{
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Gap:          6,
											Padding:      core.Symmetric(4, 10),
											CornerRadius: 999,
											BorderWidth:  1,
										},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													if st := app.CheckoutStatus.Get(); st != nil {
														return fmt.Sprintf("+%d", st.Additions)
													}
													return ""
												},
												Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium},
												StyleFunc: func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
											},
											core.Text{
												ContentFunc: func() string {
													if st := app.CheckoutStatus.Get(); st != nil {
														return fmt.Sprintf("-%d", st.Deletions)
													}
													return ""
												},
												Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium},
												StyleFunc: func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
											},
										},
									},
								},
							}
						},
					},
					composerDropTarget(cx, app, core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760)},
						// chat.Composer reports neither its focus nor its arrow keys, so the wrapper follows the focus inside it and binds Up/Down only while it holds the focus over an empty or recalled draft. See https://github.com/nsgo-dev/nsgo/issues/2971.
						OnFocusIn:  func() { composerFocused.Set(true) },
						OnFocusOut: func() { composerFocused.Set(false) },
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
								OnPaste:         app.AttachPasted,
								State:           convState,
								Draft:           app.ComposerDraft.Get,
								OnDraftChange:   app.UpdateComposerDraft,
								Label:           locales.ComposerPlaceholder(cx),
								PlaceholderFunc: func() string { return locales.ComposerPlaceholder(cx) },
								SendLabel:       locales.AgentSend(cx),
								StopLabel:       locales.AgentStop(cx),
								Running:         isRunning,
								SendDisabled:    app.SelectedAgentMoved,
								OnSend:          func() { app.SendPrompt(app.ComposerDraft.GetUntracked()) },
								OnStop:          app.StopActiveAgent,
								HasAttachments:  func() bool { return len(app.PendingAttachments.Get()) > 0 },
								Attachments: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Padding: core.Symmetric(4, 8)},
										Children: []core.Node{
											core.Each(app.PendingAttachments.Get, state.AttachmentKey,
												func(cx *core.Scope, item func() protocol.AgentAttachment, _ func() int) core.Node {
													att := item()
													icon, label, testID := lucide.Paperclip, att.Name, ""
													if protocol.IsForgeAttachment(att) {
														icon, label = lucide.CircleDot, state.ForgeAttachmentLabel(att)
														if att.Type == protocol.AttachmentForgeChangeRequest {
															icon = lucide.GitPullRequest
														}
														testID = "composer-forge-attachment-" + strings.ReplaceAll(state.AttachmentKey(att), ":", "-")
													}
													if protocol.IsContextAttachment(att) {
														icon, label, testID = contextAttachmentIcon(att), state.ContextAttachmentLabel(att), "composer-context-attachment-"+att.Type
													}
													return core.View{
														TestID: testID,
														Style: core.Style{
															Direction:    core.Row,
															AlignItems:   core.AlignCenter,
															Gap:          4,
															Padding:      core.Symmetric(3, 8),
															CornerRadius: 999,
															BorderWidth:  1,
														},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
														},
														Children: []core.Node{
															ui.Icon(icon, 11, colors.Muted),
															core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 11.5, MaxWidth: core.Pt(260)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
															ui.IconButton{
																Icon:    lucide.X,
																Size:    16,
																Label:   "Remove attachment",
																OnPress: func() { app.RemovePendingAttachment(att) },
															},
														},
													}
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
								SuggestLabel: "Workspace files",
								Suggest: func(query string) []chat.Suggestion {
									q := strings.ToLower(query)
									var out []chat.Suggestion
									for _, cmd := range app.Commands.GetUntracked() {
										if q == "" || strings.Contains(strings.ToLower(cmd.Name), q) {
											out = append(out, chat.Suggestion{
												SuggestItem: base.SuggestItem{
													ID:     "cmd:" + cmd.Name,
													Label:  cmd.Name,
													Detail: cmd.Description,
													Insert: cmd.Name + " ",
												},
												Icon: lucide.Terminal,
											})
											if len(out) >= 8 {
												break
											}
										}
									}
									for _, sk := range app.Skills.GetUntracked() {
										if q == "" || strings.Contains(strings.ToLower(sk.Name), q) {
											out = append(out, chat.Suggestion{
												SuggestItem: base.SuggestItem{
													ID:     "skill:" + sk.Name,
													Label:  "@" + sk.Name,
													Detail: sk.Description,
													Insert: "Use skill `" + sk.Name + "`: ",
												},
												Icon: lucide.Sparkles,
											})
											if len(out) >= 11 {
												break
											}
										}
									}
									// Other agents, active, archived or on connected hosts, referenced by identity (T3 Code ThreadLinkPicker).
									for i, a := range app.AgentRefCandidates(query) {
										if i >= agentRefSuggestions {
											break
										}
										out = append(out, agentRefSuggestion(cx, a))
									}
									for _, f := range app.WorkspaceFiles.GetUntracked() {
										if q == "" || strings.Contains(strings.ToLower(f.Path), q) {
											out = append(out, chat.Suggestion{
												SuggestItem: base.SuggestItem{
													ID:     f.Path,
													Label:  f.Name,
													Detail: f.Path,
													Insert: "@" + f.Path + " ",
												},
												Icon: lucide.FileText,
											})
											if len(out) >= 10 {
												break
											}
										}
									}
									return out
								},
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
			},
		},
	}
}

func emptyChatState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	suggestions := []struct {
		label  string
		prompt string
	}{
		{"Inspect project structure", "Inspect the files in this workspace and summarize the architecture."},
		{"Review git diff", "Review the current git changes and call out any risks or missing tests."},
		{"Test permission flow", "Run shell verification check with permission."},
	}
	chips := make([]core.Node, 0, len(suggestions))
	for _, sg := range suggestions {
		s := sg
		chips = append(chips, ui.Button{
			Text:    s.label,
			Variant: ui.ButtonOutline,
			Size:    ui.SizeSmall,
			OnPress: func() { app.SendPrompt(s.prompt) },
		})
	}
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
			core.View{
				Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 8, Margin: core.Edges{Top: 8}},
				Children: chips,
			},
		},
	}
}

func timelineRowNode(cx *core.Scope, app *state.AppState, itemFn func() protocol.TimelineRow, conv *chat.ConversationState, promptRefs map[int64]*core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	row := itemFn()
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
												if att.Type == protocol.AttachmentResponseQuote || att.Type == protocol.AttachmentSideChatResult {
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
						cx.SetClipboard(app.MessagePromptLink(app.SelectedAgentID.GetUntracked(), itemFn().Item.Text))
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
							RenderDiagram:   diagram.RenderDiagram,
							RenderMath:      formula.RenderMath,
							OnLinkPress:     func(e textview.LinkPressEvent) { openReplyLink(cx, app, e.URL) },
							RenderImage:     func(cx *core.Scope, img textview.Image) core.Node { return replyImage(cx, app, img) },
						},
						quoteSelectionButton(cx, app, itemFn, selection),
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
								ui.IconButton{
									Icon:      lucide.Copy,
									Size:      24,
									LabelFunc: func() string { return locales.AgentCopyMessage(cx) },
									OnPress: func() {
										cx.SetClipboard(itemFn().Item.Text)
										app.NotifyInfo("Copied response")
									},
								},
								ui.IconButton{
									Icon:  lucide.Volume2,
									Size:  24,
									Label: "Read aloud",
									OnPress: func() {
										app.SpeakText(itemFn().Item.Text)
									},
								},
								ui.IconButton{
									Icon:  lucide.GitFork,
									Size:  24,
									Label: "Fork from here",
									OnPress: func() {
										if ag := app.SelectedAgent(); ag != nil {
											app.ForkAgent(ag.ID, itemFn().Sequence)
										}
									},
								},
								ui.IconButton{
									Icon:  lucide.RotateCcw,
									Size:  24,
									Label: "Rewind to here",
									OnPress: func() {
										rCopy := itemFn()
										app.RewindTargetRow.Set(&rCopy)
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
				base.Button{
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
										return ui.IconButton{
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
								ui.IconButton{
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
				core.Show{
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

	case protocol.TimelineGoalTurn:
		return goalTurnRow(cx, itemFn)

	case protocol.TimelineGoalAchieved:
		return goalAchievedDivider(cx, itemFn)

	case protocol.TimelineVisual:
		return visualTimelineCard(cx, app, itemFn)

	case protocol.TimelineAutoReview:
		return autoReviewRow(cx, itemFn)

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

// pendingPermissionsBar shows the permission requests of the selected agent and of its child agents, each child's labelled with its title, with the decision buttons answering the agent that asks.
func pendingPermissionsBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	perms := func() []pendingApproval { return pendingApprovals(app) }
	return core.Show{
		When: func() bool { return len(perms()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "permission-bar",
				Style:  core.Style{Padding: core.Symmetric(8, 16), Gap: 8, FlexShrink: core.NoShrink, AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.Each(perms, func(p pendingApproval) string { return p.ID },
						func(cx *core.Scope, item func() pendingApproval, _ func() int) core.Node {
							p := item()
							testID := ""
							if p.FromTitle != "" {
								testID = "child-approval-" + p.AgentID
							}
							decide := func(dec protocol.PermissionDecision) func() {
								return func() {
									cur := item()
									app.ResolvePermission(cur.AgentID, cur.ID, dec)
								}
							}
							return core.View{
								TestID: testID,
								Style: core.Style{
									Width:        core.Pct(100),
									MaxWidth:     core.Pt(760),
									Padding:      core.All(12),
									CornerRadius: 10,
									BorderWidth:  1,
									Gap:          8,
								},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Raised(), BorderColor: theme.StatusWarning(cx.Dark())}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											ui.Icon(lucide.ShieldAlert, 16, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
											ui.Textf(func() string {
												title := locales.PermissionTitle(cx)
												if from := item().FromTitle; from != "" {
													title = locales.PermissionFromChild(cx, from)
												}
												return title + " · " + item().ToolName
											}, 13, ui.Medium, colors.Text),
										},
									},
									core.Text{
										Content:   nonEmpty(p.Command, p.Description),
										Style:     core.Style{FontFamily: ui.Mono, FontSize: 12},
										StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
									},
									autoReviewNoteRow(cx, p.AutoReview),
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 8},
										Children: []core.Node{
											ui.Button{
												TestID:   "perm-allow-once",
												TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												OnPress:  decide(protocol.PermissionAllowOnce),
											},
											ui.Button{
												TestID:   "perm-allow-always",
												TextFunc: func() string { return locales.PermissionAllowAlways(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  decide(protocol.PermissionAllowAlways),
											},
											ui.Button{
												TestID:   "perm-deny",
												TextFunc: func() string { return locales.PermissionDeny(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress:  decide(protocol.PermissionDeny),
											},
										},
									},
								},
							}
						}),
				},
			}
		},
	}
}

func composerAccessories(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	compactChip := func(testID string, icon func() *core.SVG, text func() string) core.Node {
		return core.View{
			TestID: testID,
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				Padding:      core.Symmetric(4, 7),
				CornerRadius: 6,
			},
			Children: []core.Node{
				// SVGFunc keeps the provider chip's brand mark in step with the selected provider.
				core.Icon{
					SVGFunc:   icon,
					Style:     core.Style{Width: core.Pt(13), Height: core.Pt(13), FlexShrink: core.Shrink(0)},
					StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
				},
				core.Text{
					ContentFunc: text,
					MaxLines:    1,
					Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
				},
				ui.Icon(lucide.ChevronDown, 11, colors.Muted),
			},
		}
	}

	return core.Scroll{
		Horizontal: true,
		Style:      core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					// + Attach file/image button (uploads via binary file transfer!)
					ui.IconButton{
						TestID:    "btn-attach-file",
						Icon:      lucide.Plus,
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

					// Forge issue / change request picker, shown when origin is on a recognized forge.
					core.Show{
						When: func() bool { return app.CurrentForge() != nil },
						Then: func(cx *core.Scope) core.Node { return composerForgeMenu(cx, app) },
					},

					// Provider, model, mode, thinking and provider option controls
					core.Group(composerProviderControls(cx, app, compactChip)),

					// Profile quick-picker chip
					core.Show{
						When: func() bool { return len(app.ApplicableProfiles()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							profileOpen := core.NewSignal(cx, false)
							profileLabel := func() string {
								pid := app.SelectedProfileID.Get()
								for _, p := range app.Profiles.Get() {
									if p.ID == pid {
										return p.Name
									}
								}
								return locales.ProfilePickerLabel(cx)
							}
							return ui.Menu{
								Open:         profileOpen.Get,
								OnOpenChange: func(open bool, _ base.Reason) { profileOpen.Set(open) },
								Face:         compactChip("composer-profile", lucide.UserCheck, profileLabel),
								Children: []core.Node{
									core.Each(app.ApplicableProfiles, func(p protocol.AgentProfile) string { return p.ID },
										func(cx *core.Scope, item func() protocol.AgentProfile, _ func() int) core.Node {
											p := item()
											return ui.MenuItem{
												Text: p.Name,
												OnSelect: func() {
													profileOpen.Set(false)
													app.ApplyProfile(p)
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
}

func composerTrailing(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			chat.ContextMeter{
				Label: "Context window",
				Title: "Context window",
				Fraction: func() float64 {
					ag := app.SelectedAgent()
					if ag == nil || ag.Usage == nil || ag.Usage.ContextWindowMaxTokens <= 0 {
						return -1
					}
					return float64(ag.Usage.ContextWindowUsed) / float64(ag.Usage.ContextWindowMaxTokens)
				},
				Value: func() string {
					ag := app.SelectedAgent()
					if ag == nil || ag.Usage == nil || ag.Usage.ContextWindowMaxTokens <= 0 {
						return "—"
					}
					pct := int(100 * float64(ag.Usage.ContextWindowUsed) / float64(ag.Usage.ContextWindowMaxTokens))
					return fmt.Sprintf("%d / %d (%d%%)", ag.Usage.ContextWindowUsed, ag.Usage.ContextWindowMaxTokens, pct)
				},
			},
			composerStashMenu(cx, app),
			composerSendMenu(cx, app),
			ui.IconButton{
				TestID: "btn-voice-overlay",
				Icon:   lucide.AudioLines,
				LabelFunc: func() string {
					return locales.VoiceOverlayTitle(cx)
				},
				OnPress: func() {
					app.VoiceOverlayOpen.Set(true)
				},
			},
			ui.IconButton{
				TestID: "btn-voice-dictate",
				Icon: func() *core.SVG {
					if app.VoiceRecording.Get() {
						return lucide.MicOff()
					}
					return lucide.Mic()
				},
				LabelFunc: func() string {
					if app.VoiceRecording.Get() {
						return locales.ComposerVoiceStop(cx)
					}
					return locales.ComposerVoice(cx)
				},
				OnPress: func() {
					app.ToggleVoiceDictation(cx)
				},
			},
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

// composerForgeMenu lists the workspace forge's open issues and change requests and attaches the chosen one to the prompt (Paseo's composer "Issues and PRs" context picker). It is a separate menu because chat.Composer Suggest rows can only insert text (https://github.com/nsgo-dev/nsgo/issues/2972).
func composerForgeMenu(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	fc := app.ForgeComposer
	return ui.Menu{
		TestID:    "btn-attach-forge",
		LabelFunc: func() string { return locales.ComposerAttachForge(cx) },
		Open:      open.Get,
		OnOpenChange: func(o bool, _ base.Reason) {
			open.Set(o)
			if o {
				app.RefreshForgeItems()
			}
		},
		Face: core.View{
			Style: core.Style{Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
			Children: []core.Node{
				ui.Icon(lucide.GitPullRequest, 14, colors.Muted),
			},
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return fc.Loading.Get() && len(fc.Items.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{TextFunc: func() string { return locales.ComposerForgeLoading(cx) }, Disabled: func() bool { return true }}
				},
			},
			core.Show{
				When: func() bool { return !fc.Loading.Get() && len(fc.Items.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{TextFunc: func() string { return locales.ComposerForgeEmpty(cx) }, Disabled: func() bool { return true }}
				},
			},
			core.Each(fc.Items.Get, func(it protocol.ForgeItem) string { return it.Kind + ":" + strconv.Itoa(it.Number) },
				func(cx *core.Scope, item func() protocol.ForgeItem, _ func() int) core.Node {
					it := item()
					icon := lucide.CircleDot
					if it.Kind == protocol.ForgeItemChangeRequest {
						icon = lucide.GitPullRequest
					}
					return ui.MenuItem{
						TestID: "forge-item-" + it.Kind + "-" + strconv.Itoa(it.Number),
						Text:   state.ForgeItemLabel(it),
						Icon:   icon,
						OnSelect: func() {
							open.Set(false)
							app.AttachForgeItem(it)
						},
					}
				}),
		},
	}
}
