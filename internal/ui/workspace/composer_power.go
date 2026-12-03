package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// Composer power tools (T3 Code): the stash menu, the send options menu, the floating Quote button over a selected response, and the chips of quoted responses and agent references.

// runComposerAction performs a composer keyboard action (state.ShortcutGroupComposer).
func runComposerAction(app *state.AppState, id string) {
	draft := app.ComposerDraft.GetUntracked()
	switch id {
	case "composer.stash":
		app.Chat.StashComposer()
	case "composer.send.background":
		app.SendPromptInBackground(draft)
	case "composer.send.alternate":
		app.SendPromptAlternate(draft)
	case "composer.paste.text":
		app.PasteComposerText()
	}
}

func contextAttachmentIcon(a protocol.AgentAttachment) func() *core.SVG {
	switch a.Type {
	case protocol.AttachmentAgentRef:
		return lucide.Bot
	case protocol.AttachmentSideChatResult:
		return lucide.MessageSquareQuote
	}
	return lucide.TextQuote
}

// sentQuoteChip shows a quoted excerpt or side chat answer a sent prompt carried; it is not pressable, since the quote is the message's own context.
func sentQuoteChip(cx *core.Scope, att protocol.AgentAttachment) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 9), CornerRadius: 6, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} },
		Children: []core.Node{
			ui.Icon(contextAttachmentIcon(att), 12, colors.Muted),
			core.Text{Content: state.ResponseQuoteLabel(att), MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(320)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		},
	}
}

// composerIconFace is a menu trigger drawn as a compact icon, as the forge picker's.
func composerIconFace(cx *core.Scope, icon func() *core.SVG, children ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:    core.Style{Direction: core.Row, Height: core.Pt(26), MinWidth: core.Pt(26), Padding: core.Symmetric(0, 6), Gap: 4, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
		Children: append([]core.Node{ui.Icon(icon, 14, colors.Muted)}, children...),
	}
}

// composerStashMenu is the stash badge: the number of stashed prompts, opening the list to restore or delete one (T3 Code ComposerStashBadge and ComposerStashMenu). It shows only while the stash holds prompts.
func composerStashMenu(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	return core.Show{
		When: func() bool { return len(app.Chat.StashEntries()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return ui.Menu{
				TestID:       "composer-stash",
				LabelFunc:    func() string { return locales.ComposerStashList(cx) },
				Open:         open.Get,
				OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				Face: composerIconFace(cx, lucide.Layers, core.Text{
					ContentFunc: func() string { return strconv.Itoa(len(app.Chat.StashEntries())) },
					Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, FontFamily: ui.Mono},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
				}),
				Children: []core.Node{
					core.Each(app.Chat.StashEntries, func(e state.PromptStashEntry) string { return e.ID },
						func(cx *core.Scope, item func() state.PromptStashEntry, index func() int) core.Node {
							return ui.MenuItem{
								TestID: "composer-stash-entry-" + strconv.Itoa(index()),
								Icon:   lucide.ArchiveRestore,
								TextFunc: func() string {
									e := item()
									if s := state.PromptStashSnippet(e); s != "" {
										return s
									}
									return locales.ComposerStashAttachments(cx, len(e.Attachments))
								},
								Trailing: core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
									Children: []core.Node{
										ui.IconButton{
											TestID:    "composer-stash-save-prompt-" + strconv.Itoa(index()),
											Icon:      lucide.BookmarkPlus,
											Size:      20,
											LabelFunc: func() string { return locales.SavedPromptSaveAs(cx) },
											OnPress: func() {
												open.Set(false)
												app.Prompts.SaveStashAsPrompt(item().ID)
											},
										},
										ui.IconButton{
											TestID:    "composer-stash-delete-" + strconv.Itoa(index()),
											Icon:      lucide.X,
											Size:      20,
											LabelFunc: func() string { return locales.ComposerStashDelete(cx) },
											OnPress:   func() { app.Chat.DeleteStash(item().ID) },
										},
									},
								},
								OnSelect: func() {
									open.Set(false)
									app.Chat.RestoreStash(item().ID)
								},
							}
						}),
				},
			}
		},
	}
}

// composerSendMenu offers the alternate sends beside Send: start in the background from a new-agent draft, send and start a new agent from an agent, and steer a running turn (T3 Code composer.sendBackground, composer.sendAndNewThread and composer.sendAlternate), then the saved prompts to run.
func composerSendMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	empty := func() bool { return strings.TrimSpace(app.ComposerDraft.Get()) == "" }
	key := func(id string) string { return app.Shell.ShortcutCombo(id) }
	return ui.Menu{
		TestID:       "composer-send-options",
		LabelFunc:    func() string { return locales.ComposerSendOptions(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Placement:    core.PlaceTop,
		Face:         composerIconFace(cx, lucide.ChevronUp),
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if app.SelectedAgentID.Get() == "" {
					return ui.MenuItem{
						TestID:   "composer-send-background",
						Icon:     lucide.Layers,
						TextFunc: func() string { return locales.ComposerSendBackground(cx) },
						Shortcut: key("composer.send.background"),
						Disabled: empty,
						OnSelect: func() {
							open.Set(false)
							app.SendPromptInBackground(app.ComposerDraft.GetUntracked())
						},
					}
				}
				return ui.MenuItem{
					TestID:   "composer-send-and-new",
					Icon:     lucide.SquarePen,
					TextFunc: func() string { return locales.ComposerSendAndNew(cx) },
					Shortcut: key("composer.send.background"),
					Disabled: empty,
					OnSelect: func() {
						open.Set(false)
						app.SendPromptAndNew(app.ComposerDraft.GetUntracked())
					},
				}
			}),
			core.Show{
				When: app.SelectedAgentRunning,
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{
						TestID:   "composer-send-steer",
						Icon:     lucide.Navigation,
						TextFunc: func() string { return locales.ComposerSendSteer(cx) },
						Shortcut: key("composer.send.alternate"),
						Disabled: empty,
						OnSelect: func() {
							open.Set(false)
							app.SendPromptAlternate(app.ComposerDraft.GetUntracked())
						},
					}
				},
			},
			ui.MenuItem{
				TestID:   "composer-stash-prompt",
				Icon:     lucide.Archive,
				TextFunc: func() string { return locales.ComposerStash(cx) },
				Shortcut: key("composer.stash"),
				Disabled: func() bool { return empty() && len(app.PendingAttachments.Get()) == 0 },
				OnSelect: func() {
					open.Set(false)
					app.Chat.StashComposer()
				},
			},
			composerPromptItems(cx, app, func() { open.Set(false) }),
		},
	}
}

// quoteSelectionButton floats a Quote button over the text selected in an assistant response; it cites the selection in the composer (T3 Code AssistantSelectionToolbar).
func quoteSelectionButton(cx *core.Scope, app *state.AppState, agentID func() string, itemFn func() protocol.TimelineRow, selection *core.Signal[core.TextSelection]) core.Node {
	selected := func() string {
		sel := selection.Get()
		if strings.TrimSpace(sel.Markdown) != "" {
			return sel.Markdown
		}
		return sel.Text
	}
	return core.Show{
		When: func() bool { return strings.TrimSpace(selected()) != "" && selection.Get().Bounds.Size.Height > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Position: core.Absolute, ZIndex: 10},
				StyleFunc: func() core.Style {
					b := selection.Get().Bounds
					// Above the selection, or below it when it starts at the top of the response.
					top := b.Origin.Y - 32
					if top < 0 {
						top = b.Origin.Y + b.Size.Height + 4
					}
					return core.Style{Top: core.Pt(top), Left: core.Pt(b.Origin.X)}
				},
				Children: []core.Node{
					ui.Button{
						TestID:   "quote-selection",
						TextFunc: func() string { return locales.ComposerQuote(cx) },
						Icon:     lucide.TextQuote,
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							text := core.Untracked(cx, selected)
							selection.Set(core.TextSelection{})
							app.AttachResponseQuote(core.Untracked(cx, agentID), itemFn().Item.ID, text)
						},
					},
				},
			}
		},
	}
}

// composerBoardsMenu lists the To do cards of the workspace's project boards; choosing one puts its prompt and attachments in this composer and links the card to the open agent, whose next finished turn moves it to review (Alma's ▶ run a card in the open chat).
func composerBoardsMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	return ui.Menu{
		TestID:    "btn-composer-boards",
		LabelFunc: func() string { return locales.ComposerBoards(cx) },
		Open:      open.Get,
		OnOpenChange: func(o bool, _ base.Reason) {
			open.Set(o)
			if ws := app.SelectedWorkspace(); o && ws != nil {
				app.Boards.Load(ws.ProjectID)
			}
		},
		Face: composerIconFace(cx, lucide.SquareKanban),
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(app.Boards.TodoCardsForComposer()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{TextFunc: func() string { return locales.ComposerBoardsEmpty(cx) }, Disabled: func() bool { return true }}
				},
			},
			core.Each(app.Boards.TodoCardsForComposer, func(c protocol.BoardCard) string { return c.ID },
				func(cx *core.Scope, item func() protocol.BoardCard, _ func() int) core.Node {
					c := item()
					return ui.MenuItem{
						TestID: "composer-board-card-" + c.ID,
						Text:   c.Title,
						Icon:   lucide.Play,
						OnSelect: func() {
							open.Set(false)
							app.Boards.RunInChat(c)
						},
					}
				}),
		},
	}
}
