package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionMenuItems are the items a session's menus share, the session pill's context menu and the chat header's ⋯: regenerate its title, move it to another host, list its files, copy its link and archive it. testID names an item by its action.
func sessionMenuItems(cx *core.Scope, app *state.AppState, sessionID func() string, testID func(action string) string) core.Node {
	id := func() string { return core.Untracked(cx, sessionID) }
	return core.Group{
		motion.MenuItem{
			TestID:   testID("regenerate-title"),
			Icon:     lucide.Sparkles,
			TextFunc: func() string { return locales.TitleRegenerate(cx) },
			Disabled: func() bool { return app.Titles.SessionRunning(sessionID()) },
			OnSelect: func() { app.Titles.RegenerateSession(id()) },
		},
		motion.MenuItem{
			TestID:   testID("move"),
			Icon:     lucide.ArrowRightLeft,
			TextFunc: func() string { return locales.SessionMoveAction(cx) },
			OnSelect: func() { app.SessionMove.Open(id(), "", "") },
		},
		core.Show{When: app.SessionFiles.Available, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   testID("files"),
				Icon:     lucide.Files,
				TextFunc: func() string { return locales.SessionFilesTitle(cx) },
				OnSelect: func() { app.SessionFiles.Open(id()) },
			}
		}},
		motion.MenuItem{
			TestID:   testID("copy-link"),
			Icon:     lucide.Link,
			TextFunc: func() string { return locales.ComposerCopySessionLink(cx) },
			OnSelect: func() { app.CopySessionLink(id()) },
		},
		motion.MenuItem{
			TestID:   testID("archive"),
			Icon:     lucide.Archive,
			TextFunc: func() string { return locales.SessionArchive(cx) },
			OnSelect: func() { app.ArchiveSession(id()) },
		},
	}
}

// chatHeader is the chat's three header controls for the session on screen: find in the transcript (mod+f; chat.Conversation's find bar is "chat-find"), the context ring, whose menu compacts and sets auto-compact, and ⋯ with the agent's worker and the rest of the chat's actions. rewind opens the rewind dialog on the session's last prompt.
func chatHeader(cx *core.Scope, app *state.AppState, conv *chat.ConversationState, rewind func(), view func() *state.TimelineView) core.Node {
	open, workerOpen := core.NewSignal(cx, false), core.NewSignal(cx, false)
	sessionID := app.SelectedSessionID.Get
	app.WatchAgentWorker(cx)
	return core.View{
		TestID: "chat-header",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
		Children: []core.Node{
			motion.IconButton{
				TestID:    "btn-chat-find",
				Icon:      lucide.FileSearch,
				Size:      26,
				Selected:  conv.SearchOpen,
				LabelFunc: func() string { return locales.ChatFindPlaceholder(cx) },
				OnPress: func() {
					if conv.SearchOpen() {
						conv.CloseSearch()
					} else {
						conv.OpenSearch()
					}
				},
			},
			contextMeterMenu(cx, app),
			core.Dynamic(func(cx *core.Scope) core.Node {
				return motion.Menu{
					TestID:    "chat-more",
					LabelFunc: func() string { return locales.ChatMoreActions(cx) },
					Open:      open.Get,
					OnOpenChange: func(o bool, _ base.Reason) {
						open.Set(o)
						if o {
							app.LoadTimelinePrompts(app.SelectedSessionID.GetUntracked())
						}
					},
					Align: core.AlignEnd,
					Trigger: ui.Button{
						Icon:    lucide.Ellipsis,
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
					},
					Children: []core.Node{
						workerMenuItem(cx, app, func() { workerOpen.Set(true) }),
						motion.MenuItem{
							TestID:   "chat-more-search",
							Icon:     lucide.Search,
							TextFunc: func() string { return shortcuts.Label(cx, "search.chats") },
							Shortcut: app.Shell.ShortcutCombo("search.chats"),
							OnSelect: func() { app.ChatSearchOpen.Set(true) },
						},
						motion.MenuItem{
							TestID:   "chat-more-export",
							Icon:     lucide.Copy,
							TextFunc: func() string { return locales.ChatExportMarkdown(cx) },
							OnSelect: app.CopyActiveConversation,
						},
						motion.MenuItem{
							TestID:   "chat-more-save",
							Icon:     lucide.Download,
							TextFunc: func() string { return locales.ChatSaveFile(cx) },
							OnSelect: app.SaveActiveConversation,
						},
						motion.MenuItem{
							TestID:   "chat-more-import",
							Icon:     lucide.ClockFading,
							TextFunc: func() string { return locales.ImportSessionTitle(cx) },
							OnSelect: func() { app.ImportSessionOpen.Set(true) },
						},
						ui.MenuSeparator{},
						motion.MenuItem{
							TestID:   "chat-more-side-chat",
							Icon:     lucide.MessageSquarePlus,
							TextFunc: func() string { return locales.SideChatAsk(cx) },
							OnSelect: app.AskInSideChat,
						},
						motion.MenuItem{
							TestID:   "chat-more-fork",
							Icon:     lucide.GitFork,
							TextFunc: func() string { return locales.SessionFork(cx) },
							OnSelect: func() { app.ForkSession(app.SelectedSessionID.GetUntracked(), 0) },
						},
						motion.MenuItem{
							TestID:   "chat-more-rewind",
							Icon:     lucide.RotateCcw,
							TextFunc: func() string { return locales.SessionRewind(cx) },
							OnSelect: rewind,
						},
						timelinePromptsSubmenu(cx, app, sessionID, view),
						ui.MenuSeparator{},
						sessionMenuItems(cx, app, sessionID, func(action string) string { return "chat-more-" + action }),
					},
				}
			}),
			workerDialog(cx, app, workerOpen),
		},
	}
}

// lastPromptRow is the row the header's Rewind goes back to: the latest prompt, else the latest row; false for an empty transcript.
func lastPromptRow(rows []protocol.TimelineRow) (protocol.TimelineRow, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineUserMessage {
			return rows[i], true
		}
	}
	if len(rows) > 0 {
		return rows[len(rows)-1], true
	}
	return protocol.TimelineRow{}, false
}
