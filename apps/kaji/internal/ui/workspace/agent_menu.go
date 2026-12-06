package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// agentMenuItems are the items an agent's menus share, the agent pill's context menu and the chat header's ⋯: regenerate its title, move it to another host, copy its link and archive it. testID names an item by its action.
func agentMenuItems(cx *core.Scope, app *state.AppState, agentID func() string, testID func(action string) string) core.Node {
	id := func() string { return core.Untracked(cx, agentID) }
	return core.Group{
		ui.MenuItem{
			TestID:   testID("regenerate-title"),
			Icon:     lucide.Sparkles,
			TextFunc: func() string { return locales.TitleRegenerate(cx) },
			Disabled: func() bool { return app.Titles.AgentRunning(agentID()) },
			OnSelect: func() { app.Titles.RegenerateAgent(id()) },
		},
		ui.MenuItem{
			TestID:   testID("move"),
			Icon:     lucide.ArrowRightLeft,
			TextFunc: func() string { return locales.AgentMoveAction(cx) },
			OnSelect: func() { app.AgentMove.Open(id(), "", "") },
		},
		ui.MenuItem{
			TestID:   testID("copy-link"),
			Icon:     lucide.Link,
			TextFunc: func() string { return locales.ComposerCopyAgentLink(cx) },
			OnSelect: func() { app.CopyAgentLink(id()) },
		},
		ui.MenuItem{
			TestID:   testID("archive"),
			Icon:     lucide.Archive,
			TextFunc: func() string { return locales.AgentArchive(cx) },
			OnSelect: func() { app.ArchiveAgent(id()) },
		},
	}
}

// chatHeader is the chat's three header controls for the agent on screen: find in the transcript (mod+f; chat.Conversation's find bar is "chat-find"), the context ring, whose menu compacts and sets auto-compact, and ⋯ with the rest of the chat's actions, a sheet on a phone. rewind opens the rewind dialog on the agent's last prompt.
func chatHeader(cx *core.Scope, app *state.AppState, isCompact func() bool, conv *chat.ConversationState, rewind func(), view func() *state.TimelineView) core.Node {
	open := core.NewSignal(cx, false)
	compact := func() bool { return isCompact != nil && isCompact() }
	agentID := app.SelectedAgentID.Get
	return core.View{
		TestID: "chat-header",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
		Children: []core.Node{
			ui.IconButton{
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
				presentation := base.PresentPopup
				if compact() {
					presentation = base.PresentSheet
				}
				return ui.Menu{
					TestID:    "chat-more",
					LabelFunc: func() string { return locales.ChatMoreActions(cx) },
					Open:      open.Get,
					OnOpenChange: func(o bool, _ base.Reason) {
						open.Set(o)
						if o {
							app.LoadTimelinePrompts(app.SelectedAgentID.GetUntracked())
						}
					},
					Presentation: presentation,
					Align:        core.AlignEnd,
					Trigger: ui.Button{
						Icon:    lucide.Ellipsis,
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
					},
					Children: []core.Node{
						ui.MenuItem{
							TestID:   "chat-more-search",
							Icon:     lucide.Search,
							TextFunc: func() string { return shortcuts.Label(cx, "search.chats") },
							Shortcut: app.Shell.ShortcutCombo("search.chats"),
							OnSelect: func() { app.ChatSearchOpen.Set(true) },
						},
						ui.MenuItem{
							TestID:   "chat-more-export",
							Icon:     lucide.Download,
							TextFunc: func() string { return locales.ChatExportMarkdown(cx) },
							OnSelect: app.CopyActiveConversation,
						},
						ui.MenuItem{
							TestID:   "chat-more-import",
							Icon:     lucide.ClockFading,
							TextFunc: func() string { return locales.ImportSessionTitle(cx) },
							OnSelect: func() { app.ImportSessionOpen.Set(true) },
						},
						ui.MenuSeparator{},
						ui.MenuItem{
							TestID:   "chat-more-side-chat",
							Icon:     lucide.MessageSquarePlus,
							TextFunc: func() string { return locales.SideChatAsk(cx) },
							OnSelect: app.AskInSideChat,
						},
						ui.MenuItem{
							TestID:   "chat-more-fork",
							Icon:     lucide.GitFork,
							TextFunc: func() string { return locales.AgentFork(cx) },
							OnSelect: func() { app.ForkAgent(app.SelectedAgentID.GetUntracked(), 0) },
						},
						ui.MenuItem{
							TestID:   "chat-more-rewind",
							Icon:     lucide.RotateCcw,
							TextFunc: func() string { return locales.AgentRewind(cx) },
							OnSelect: rewind,
						},
						timelinePromptsSubmenu(cx, app, agentID, view),
						ui.MenuSeparator{},
						agentMenuItems(cx, app, agentID, func(action string) string { return "chat-more-" + action }),
					},
				}
			}),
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
