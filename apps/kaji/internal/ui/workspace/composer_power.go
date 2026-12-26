package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Composer power tools (T3 Code): Send's ▾ with the stash, the floating Quote button over a selected response, and the chips of quoted responses and files, review comments and session references.

// runComposerAction performs a composer keyboard action (state.ScopeComposer) in the main composer.
func runComposerAction(app *state.AppState, id string) {
	if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
		a.Run(app)
	}
}

func contextAttachmentIcon(a protocol.SessionAttachment) func() *core.SVG {
	switch a.Type {
	case protocol.AttachmentSessionRef:
		return lucide.Bot
	case protocol.AttachmentSideChatResult:
		return lucide.MessageSquareQuote
	case protocol.AttachmentReviewComment:
		return lucide.MessageSquareText
	case protocol.AttachmentFileQuote:
		return lucide.FileText
	case protocol.AttachmentTerminalQuote:
		return lucide.Terminal
	}
	return lucide.TextQuote
}

// sentQuoteChip shows a quoted excerpt of a response or file, side chat answer or review comment a sent prompt carried; it is not pressable, since the quote is the message's own context.
func sentQuoteChip(cx *core.Scope, att protocol.SessionAttachment) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 9), CornerRadius: 6, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} },
		Children: []core.Node{
			theme.Icon(contextAttachmentIcon(att), 12, colors.Muted),
			core.Text{Content: state.ContextAttachmentLabel(att), MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(320)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		},
	}
}

// composerSendMenu is Send's ▾: the alternate sends, start in the background from a new-session draft, send and start a new session from a session, and steer a running turn (T3 Code composer.sendBackground, composer.sendAndNewThread and composer.sendAlternate), stashing the draft and the stashed prompts to restore or delete (T3 Code ComposerStashMenu), improving the draft, the saved prompts to run, and More… for the rest of the composer's commands in the command center.
func composerSendMenu(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	noText := func() bool { return strings.TrimSpace(app.ComposerDraft.Get()) == "" }
	empty := func() bool { return noText() && len(app.PendingAttachments.Get()) == 0 }
	key := func(id string) string { return app.Shell.ShortcutCombo(id) }
	return motion.Menu{
		TestID:       "composer-send-options",
		LabelFunc:    func() string { return locales.ComposerSendOptions(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Placement:    core.PlaceTop,
		Align:        core.AlignEnd,
		Face: motion.MenuFace{
			Style:    core.Style{Direction: core.Row, Height: core.Pt(26), MinWidth: core.Pt(22), Padding: core.Symmetric(0, 4), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
			Children: []core.Node{theme.Icon(lucide.ChevronDown, 14, colors.Muted)},
		},
		MaxHeight: 420,
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if app.SelectedSessionID.Get() == "" {
					return motion.MenuItem{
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
				return motion.MenuItem{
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
				When: app.SelectedSessionRunning,
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{
						TestID:   "composer-send-steer",
						Icon:     lucide.Navigation,
						TextFunc: func() string { return locales.ComposerSendSteer(cx) },
						Shortcut: key("composer.send.alternate"),
						Disabled: noText,
						OnSelect: func() {
							open.Set(false)
							app.SendPromptAlternate(app.ComposerDraft.GetUntracked())
						},
					}
				},
			},
			sendLaterMenu(cx, app, empty, func() { open.Set(false) }),
			motion.MenuItem{
				TestID:   "composer-stash-prompt",
				Icon:     lucide.Archive,
				TextFunc: func() string { return locales.ComposerStash(cx) },
				Shortcut: key("composer.stash"),
				Disabled: empty,
				OnSelect: func() {
					open.Set(false)
					app.Chat.StashComposer()
				},
			},
			core.Show{When: app.Improver.Available, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "composer-improve-prompt",
					Icon:     lucide.WandSparkles,
					TextFunc: func() string { return locales.ImprovePrompt(cx) },
					Disabled: func() bool { return !app.Improver.Offered() },
					OnSelect: func() {
						open.Set(false)
						app.Improver.Improve()
						app.Shell.FocusComposer.Set(true)
					},
				}
			}},
			composerStashItems(cx, app, func() { open.Set(false) }),
			composerQuickReplyItems(cx, app, func() { open.Set(false) }),
			composerPromptItems(cx, app, func() { open.Set(false) }),
			ui.MenuSeparator{},
			motion.MenuItem{
				TestID:   "composer-send-more",
				Icon:     lucide.Ellipsis,
				TextFunc: func() string { return locales.ComposerSendMore(cx) },
				OnSelect: func() {
					open.Set(false)
					app.Shell.OpenComposerCommands()
				},
			},
		},
	}
}

// composerQuickReplyItems lists the user's quick replies and leads to where they are edited. Inserting a phrase keeps it editable so the user can add context before sending, instead of silently dispatching a message.
func composerQuickReplyItems(cx *core.Scope, app *state.AppState, closeMenu func()) core.Node {
	return core.Group{
		ui.MenuSeparator{},
		ui.MenuLabel{Text: locales.QuickReplies(cx)},
		core.Each(func() []string { return app.QuickReplies(locales.For(cx)) }, func(reply string) string { return reply },
			func(cx *core.Scope, item func() string, _ func() int) core.Node {
				return motion.MenuItem{
					TestID:   "composer-quick-reply-" + item(),
					Icon:     lucide.MessageCircle,
					TextFunc: item,
					OnSelect: func() {
						closeMenu()
						// A typed draft is replaced only once the user says so; its attachments stay either way.
						key, reply := app.Chat.ActiveDraftKey(), item()
						if cur := app.Chat.Draft(key); strings.TrimSpace(cur.Text) == "" || cur.Text == reply {
							app.ComposerDraft.Set(reply)
						} else {
							app.Chat.OfferDraft(key, state.ComposerDraftEntry{Text: reply, Attachments: cur.Attachments}, "")
						}
						app.Shell.FocusComposer.Set(true)
					},
				}
			}),
		core.Show{When: app.CanEditQuickReplies, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   "composer-quick-replies-edit",
				Icon:     lucide.Pencil,
				TextFunc: func() string { return locales.QuickRepliesEdit(cx) },
				OnSelect: func() {
					closeMenu()
					app.OpenSetting("prompts.quick-replies")
				},
			}
		}},
	}
}

// composerStashItems lists the stashed prompts in Send's ▾, newest first, to restore one, save it as a prompt or delete it; they show only while the stash holds prompts.
func composerStashItems(cx *core.Scope, app *state.AppState, closeMenu func()) core.Node {
	return core.Show{
		When: func() bool { return len(app.Chat.StashEntries()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				ui.MenuSeparator{},
				ui.MenuLabel{Text: locales.ComposerStashList(cx)},
				core.Each(app.Chat.StashEntries, func(e state.PromptStashEntry) string { return e.ID },
					func(cx *core.Scope, item func() state.PromptStashEntry, index func() int) core.Node {
						return motion.MenuItem{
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
									motion.IconButton{
										TestID:    "composer-stash-save-prompt-" + strconv.Itoa(index()),
										Icon:      lucide.BookmarkPlus,
										Size:      20,
										LabelFunc: func() string { return locales.SavedPromptSaveAs(cx) },
										OnPress: func() {
											closeMenu()
											app.Prompts.SaveStashAsPrompt(item().ID)
										},
									},
									motion.IconButton{
										TestID:    "composer-stash-delete-" + strconv.Itoa(index()),
										Icon:      lucide.X,
										Size:      20,
										LabelFunc: func() string { return locales.ComposerStashDelete(cx) },
										OnPress:   func() { app.Chat.DeleteStash(item().ID) },
									},
								},
							},
							OnSelect: func() {
								closeMenu()
								app.Chat.RestoreStash(item().ID)
							},
						}
					}),
			}
		},
	}
}

// quoteSelectionButton floats a Quote button over the text selected in rendered Markdown, an assistant response or a document; quote cites the selection in the composer (T3 Code AssistantSelectionToolbar).
func quoteSelectionButton(cx *core.Scope, selection *core.Signal[core.TextSelection], quote func(text string)) core.Node {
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
			colors := ui.ColorsOf(cx)
			return core.View{
				// The button's own fill lets the text under it through.
				Style: core.Style{Position: core.Absolute, ZIndex: 10, CornerRadius: ui.RadiusControl},
				StyleFunc: func() core.Style {
					b := selection.Get().Bounds
					// Above the selection, or below it when it starts at the top of the text.
					top := b.Origin.Y - 32
					if top < 0 {
						top = b.Origin.Y + b.Size.Height + 4
					}
					return core.Style{Top: core.Pt(top), Left: core.Pt(b.Origin.X), Background: colors.Surface()}
				},
				Children: []core.Node{
					motion.Action{
						TestID:   "quote-selection",
						TextFunc: func() string { return locales.ComposerQuote(cx) },
						Icon:     lucide.TextQuote,
						Variant:  ui.ButtonSecondary,
						Style:    core.Style{CornerRadius: ui.RadiusControl},
						Size:     ui.SizeSmall,
						OnPress: func() {
							text := core.Untracked(cx, selected)
							selection.Set(core.TextSelection{})
							quote(text)
						},
					},
				},
			}
		},
	}
}
