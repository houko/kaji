package screens

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// botGroupPage is what the page of an open group keeps, on the desktop and on a phone.
type botGroupPage struct {
	draft              *core.Signal[string]
	replyTo            *core.Signal[*protocol.BotGroupMessage]
	editName, editDesc *core.Signal[string]
	memDraft           *core.Signal[string]
	members            *core.Memo[[]protocol.Bot]
	active             *core.Memo[[]protocol.SessionSnapshot]
	needsYou           func() int
	mention            func(handle string)
	send               func()
	update             func(func(*protocol.BotGroup))
	toggleMember       func(botID string)
}

// botGroupPhonePage is an open group under its page header.
func botGroupPhonePage(cx *core.Scope, app *state.AppState, g botGroupPage) core.Node {
	tab := func(t state.BotGroupTab, page func(*core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return app.Bots.ActiveGroupTab.Get() == t }, Then: page}
	}
	return core.View{Style: phone.Fill, Children: []core.Node{
		botGroupPhoneTabs(cx, app, g.needsYou),
		tab(state.BotGroupTabChat, func(cx *core.Scope) core.Node { return botGroupPhoneChat(cx, app, g) }),
		tab(state.BotGroupTabWork, func(cx *core.Scope) core.Node { return botGroupPhoneWork(cx, app) }),
		tab(state.BotGroupTabMemory, func(cx *core.Scope) core.Node { return botGroupPhoneMemory(cx, app, g) }),
		tab(state.BotGroupTabSettings, func(cx *core.Scope) core.Node { return botGroupPhoneSettings(cx, app, g) }),
	}}
}

func botGroupReadOnly(app *state.AppState) bool {
	g := app.Bots.SelectedGroup()
	return g != nil && g.ReadOnly
}

// botGroupPhoneChat is the group's conversation: the members it can name, the messages and running turns, and the field.
func botGroupPhoneChat(cx *core.Scope, app *state.AppState, g botGroupPage) core.Node {
	end := &core.Ref{}
	cx.Effect(func() {
		if len(app.Bots.GroupMessages.Get())+len(g.active.Get()) > 0 {
			cx.Post(func() { end.ScrollToEnd(false) })
		}
	})
	list := phone.Column("bot-group-messages",
		core.View{Style: core.Style{Gap: 14, Padding: core.Symmetric(10, 0)}, Children: []core.Node{
			core.EachFunc(app.Bots.GroupMessages.Get, func(m protocol.BotGroupMessage) string { return m.ID }, equalBotGroupMessage, func(cx *core.Scope, item func() protocol.BotGroupMessage, _ func() int) core.Node {
				return botGroupPhoneMessage(cx, app, g, item)
			}),
			core.EachFunc(g.active.Get, func(ag protocol.SessionSnapshot) string { return ag.ID }, equalSessionSnapshot, func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
				return botGroupPhoneTurn(cx, app, item)
			}),
		}},
	)
	list.Ref = end
	return core.Group{
		botGroupPhoneMembers(cx, app, g),
		core.Show{When: func() bool { return len(app.Bots.GroupMessages.Get())+len(g.active.Get()) > 0 }, Then: func(cx *core.Scope) core.Node { return list }, Else: func(cx *core.Scope) core.Node {
			return phone.Empty(cx, "bot-group-messages", lucide.Users, func() string {
				if open := app.Bots.SelectedGroup(); open != nil {
					return open.Name
				}
				return ""
			}, func() string { return locales.BotsGroupEmpty(cx) })
		}},
		core.Show{When: func() bool { return botGroupReadOnly(app) }, Then: func(cx *core.Scope) core.Node { return botGroupPhoneArchive(cx, app, g) }, Else: func(cx *core.Scope) core.Node { return botGroupPhoneDock(cx, app, g) }},
	}
}

// botGroupPhoneMembers names everyone, or one member, in the message being written.
func botGroupPhoneMembers(cx *core.Scope, app *state.AppState, g botGroupPage) core.Node {
	colors := phone.ColorsOf(cx)
	chip := func(id string, text func() string, busy func() bool, press func()) core.Node {
		return base.Button{TestID: id, LabelFunc: text, OnPress: func(core.PressEvent) { press() }, Disabled: func() bool { return botGroupReadOnly(app) },
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(0, 9), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}} },
			Children: []core.Node{
				core.Show{When: busy, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 12, LineWidth: 2, Tint: colors.Up} }},
				phone.Label(text, phone.TypeBody.Merge(core.Style{FontWeight: ui.Medium}), colors.Muted, 1),
			}}
	}
	return core.Scroll{Behavior: phone.Typing, TestID: "bot-group-member-chips", Horizontal: true, HideIndicator: true, Style: core.Style{FlexShrink: core.NoShrink, Height: core.Pt(phone.Target + 1), Borders: core.Edges{Bottom: 1}}, StyleFunc: func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
	}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, Padding: core.Symmetric(0, phone.Inset-9)}, Children: []core.Node{
		chip("bot-group-mention-all", func() string { return locales.BotsGroupMentionAll(cx) }, func() bool { return false }, func() { g.mention("all") }),
		core.EachFunc(g.members.Get, func(b protocol.Bot) string { return b.ID }, equalBot, func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
			open := app.Bots.SelectedGroup
			return chip("bot-group-mention-"+item().Handle, func() string {
				if grp := open(); grp != nil && grp.LeadBotID == item().ID {
					return "@" + item().Handle + " · " + locales.BotsGroupLeadBadge(cx)
				}
				return "@" + item().Handle
			}, func() bool { grp := open(); return grp != nil && app.Bots.IsGroupBotActive(grp.ID, item().ID) }, func() { g.mention(item().Handle) })
		}),
	}}}}
}

// botGroupLine is a member's line of the conversation: its avatar, its name, what is at the right of it, and what it wrote.
func botGroupLine(cx *core.Scope, id string, avatar core.Node, name func() string, place core.Node, body ...core.Node) core.Node {
	colors := phone.ColorsOf(cx)
	head := []core.Node{phone.Label(name, phone.TypeName.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1)}
	if place != nil {
		head = append(head, place)
	}
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{
		avatar,
		core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 4}, Children: append([]core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(22)}, Children: head},
		}, body...)},
	}}
}

func botGroupPhoneMessage(cx *core.Scope, app *state.AppState, g botGroupPage, item func() protocol.BotGroupMessage) core.Node {
	colors := phone.ColorsOf(cx)
	m := item()
	id := "bot-group-msg-" + m.ID
	if m.SenderType == "system" {
		note := phone.Label(func() string { return item().Content }, phone.TypeMeta.Merge(core.Style{Padding: core.Symmetric(0, phone.Inset), TextAlign: core.TextAlignCenter}), func() core.Color {
			if item().IsError {
				return colors.Danger()
			}
			return colors.Faint()
		}, 0)
		note.TestID = id
		return note
	}
	owner := m.SenderType == "owner"
	menu := phoneMenu(cx, "bot-group-msg-more-"+m.ID, lucide.Ellipsis, func() string {
		return locales.WorkspaceHeaderMore(cx) + ", " + botGroupSenderDisplay(cx, item().SenderType, item().SenderName)
	}, func(closeThen func(func()) func()) []core.Node {
		items := []core.Node{core.Show{When: func() bool { return !botGroupReadOnly(app) }, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{TestID: "bot-group-reply-" + m.ID, Icon: lucide.Reply, TextFunc: func() string { return locales.BotsGroupReplyAction(cx) }, OnSelect: closeThen(func() { msg := item(); g.replyTo.Set(&msg) })}
		}}}
		if !owner && m.SenderID != "" {
			items = append(items, motion.MenuItem{TestID: "bot-group-continue-" + m.ID, Icon: lucide.ArrowRight, TextFunc: func() string { return locales.BotsGroupContinueDirect(cx) }, OnSelect: closeThen(func() {
				if open := app.Bots.SelectedGroup(); open != nil {
					app.Bots.ContinueWithBot(open.ID, item().SenderID, "")
				}
			})})
		}
		return items
	})
	quoted := core.Show{When: func() bool { return strings.TrimSpace(item().ReplyToSnippet) != "" }, Then: func(cx *core.Scope) core.Node {
		return phone.Label(func() string {
			q := item()
			if q.ReplyToSender != "" {
				return locales.BotsGroupReplyingTo(cx) + " " + botGroupSenderDisplay(cx, "", q.ReplyToSender) + ": " + q.ReplyToSnippet
			}
			return q.ReplyToSnippet
		}, phone.TypeMeta, colors.Faint, 1)
	}}
	if owner {
		return core.View{TestID: id, Style: core.Style{Padding: core.Edges{Left: 4, Right: phone.Inset}, Gap: 2, AlignItems: core.AlignEnd}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Left: 44}}, Children: []core.Node{quoted}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Width: core.Pct(100)}, Children: []core.Node{menu, phoneBubble(cx, func() string { return item().Content })}},
		}}
	}
	from := func() protocol.Bot {
		b := botNamed(app, item().SenderID)
		if b.Provider == "" {
			b.Provider = item().Provider
		}
		return b
	}
	place := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Margin: core.Edges{Top: -11, Bottom: -11, Right: -12}}, Children: []core.Node{
		phone.Label(func() string {
			var parts []string
			if item().Hop >= 2 {
				parts = append(parts, fmt.Sprintf("%s #%d", locales.BotsGroupHandoffBadge(cx), item().Hop))
			}
			if at := item().CreatedAt; !at.IsZero() {
				parts = append(parts, at.Local().Format("15:04"))
			}
			return strings.Join(parts, " · ")
		}, phone.TypeMeta, colors.Faint, 1),
		menu,
	}}
	return botGroupLine(cx, id, botAvatar(app, from, phone.AvatarThread, nil), func() string { return botGroupSenderDisplay(cx, item().SenderType, item().SenderName) }, place, quoted, phoneMarkdown(cx, app, func() string { return item().Content }))
}

// botGroupPhoneTurn is a member's running turn: what it asks, what it ran and what it has written so far.
func botGroupPhoneTurn(cx *core.Scope, app *state.AppState, item func() protocol.SessionSnapshot) core.Node {
	id := item().ID
	from := func() protocol.Bot { return botNamed(app, item().Labels["kaji.bot_id"]) }
	text := func() string { t, _ := latestTurnStream(app, id); return t }
	asks := sessionRequest(cx, app, func() []state.ControlRequest { return sessionRequests(app, item()) })
	work := func() []protocol.TimelineRow {
		var out []protocol.TimelineRow
		for _, r := range app.TimelineSignal(id).Get() {
			switch r.Item.Type {
			case protocol.TimelineUserMessage:
				out = nil
			case protocol.TimelineToolCall:
				out = append(out, r)
			}
		}
		return out
	}
	return core.View{TestID: "bot-group-live-" + id, Children: []core.Node{
		botGroupLine(cx, "", botAvatar(app, from, phone.AvatarThread, func() phone.Badge { return sessionBadge(item()) }), func() string { name, _ := botLabelForSession(app, item()); return name }, nil,
			core.Show{When: func() bool { return len(work()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return workspace.WorkLine(cx, "bot-group-work-"+id, work)
			}},
			core.Show{When: func() bool { return text() != "" }, Then: func(cx *core.Scope) core.Node { return phoneMarkdown(cx, app, text) }},
		),
		core.Show{When: func() bool { return len(asks()) > 0 }, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10, Padding: core.Edges{Top: 10, Right: phone.Inset, Left: phone.Inset}}, Children: []core.Node{sessionCard(app, "bot-group-perm", asks)}}
		}},
		botWorkingLine(cx, func() string { return locales.BotsGroupThinking(cx) }, "bot-group-live-stop-"+id, func() { app.Bots.StopSession(id) }, phone.TextEdge),
	}}
}

// botGroupPhoneArchive stands in for the field of a read-only group, whose members still answer alone.
func botGroupPhoneArchive(cx *core.Scope, app *state.AppState, g botGroupPage) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{TestID: "bot-group-readonly-banner", Style: core.Style{Gap: 8, Padding: core.Symmetric(10, phone.Inset), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
	}, Children: []core.Node{
		phone.Label(func() string { return locales.BotsGroupReadOnlyBanner(cx) }, phone.TypeBody, colors.Muted, 0),
		phone.Buttons(core.EachFunc(g.members.Get, func(b protocol.Bot) string { return b.ID }, equalBot, func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
			return phone.Button{TestID: "bot-group-archive-continue-" + item().Handle, Text: func() string { return item().Name }, LabelFunc: func() string { return locales.BotsGroupContinueDirect(cx) + ", " + item().Name }, Grow: true, OnPress: func() {
				if open := app.Bots.SelectedGroup(); open != nil {
					app.Bots.ContinueWithBot(open.ID, item().ID, "")
				}
			}}
		})),
	}}
}

// botGroupPhoneDock writes to the group. Typing @ offers the members over the field.
func botGroupPhoneDock(cx *core.Scope, app *state.AppState, g botGroupPage) core.Node {
	groupMessage := func() string {
		if group := app.Bots.SelectedGroup(); group != nil {
			return locales.PhoneMessage(cx, group.Name)
		}
		return locales.BotsGroupComposerPlaceholder(cx)
	}
	colors := phone.ColorsOf(cx)
	mentions := core.NewMemoFunc(cx, func() []groupMentionChoice { return groupMentions(cx, g.draft.Get(), g.members.Get()) }, nil)
	off := func() bool { return !phone.Online(app) || strings.TrimSpace(g.draft.Get()) == "" }
	send := func() {
		if !core.Untracked(cx, off) {
			g.send()
		}
	}
	return core.Group{
		core.Show{When: func() bool { return len(mentions.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Scroll{Behavior: phone.Typing, TestID: "bot-group-mention-popup", Style: core.Style{MaxHeight: core.Pt(196), FlexShrink: core.NoShrink, Borders: core.Edges{Top: 1}}, StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
			}, Children: []core.Node{core.View{Children: []core.Node{core.Each(mentions.Get, func(m groupMentionChoice) string { return m.Key }, func(cx *core.Scope, item func() groupMentionChoice, _ func() int) core.Node {
				var face core.Node
				if !item().IsAll {
					face = botAvatar(app, func() protocol.Bot { return botNamed(app, item().Key) }, phone.AvatarQueue, nil)
				}
				return core.Group{phone.ActionRow{TestID: "bot-group-mention-opt-" + item().Handle, Icon: lucide.UsersRound, Leading: face, Text: func() string {
					if item().IsAll {
						return item().Title
					}
					return botNamed(app, item().Key).Name
				}, Value: func() string {
					if item().IsAll {
						return item().Detail
					}
					return "@" + item().Handle
				}, OnPress: func() {
					if prefix, _, ok := extractTrailingMentionQuery(g.draft.GetUntracked()); ok {
						g.draft.Set(prefix + "@" + item().Handle + " ")
					} else {
						g.mention(item().Handle)
					}
				}}, phone.Hairline(cx, 50)}
			})}}}}
		}},
		core.Show{When: func() bool { return g.replyTo.Get() != nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "bot-group-reply-banner", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 4}, Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
			}, Children: []core.Node{
				theme.Icon(lucide.Reply, 18, colors.Muted),
				phone.Label(func() string {
					to := g.replyTo.Get()
					if to == nil {
						return ""
					}
					return botGroupSenderDisplay(cx, to.SenderType, to.SenderName) + ": " + protocol.PreviewText(protocol.PlainMarkdown(to.Content))
				}, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 1),
				phone.IconButton{TestID: "bot-group-reply-clear", Icon: lucide.X, Size: 20, Label: func() string { return locales.ActionCancel(cx) }, OnPress: func() { g.replyTo.Set(nil) }},
			}}
		}},
		phone.Composer{TestID: "bot-group-composer", SendID: "bot-group-send-btn", Value: g.draft.Get, OnChange: g.draft.Set, OnSend: send, Placeholder: groupMessage, SendLabel: func() string { return locales.BotsSendChat(cx) }, Disabled: func() bool { return !phone.Online(app) }},
	}
}

func botGroupPhoneWork(cx *core.Scope, app *state.AppState) core.Node {
	sheet := newBotItemSheet(cx)
	return core.Group{
		core.Show{When: func() bool { return len(app.Bots.GroupItems.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Column("bot-group-work-tab", botItemSections(cx, app, app.Bots.GroupItems.Get, "bot-group-item-", sheet))
		}, Else: func(cx *core.Scope) core.Node {
			return phone.Empty(cx, "bot-group-work-tab", lucide.ListTodo, func() string { return locales.BotsGroupWorkEmpty(cx) }, nil)
		}},
		botItemSheetOf(cx, app, sheet, app.Bots.GroupItems.Get, "bot-group-item-"),
	}
}

func botGroupPhoneMemory(cx *core.Scope, app *state.AppState, g botGroupPage) core.Node {
	id := func() string {
		if open := app.Bots.SelectedGroup(); open != nil {
			return open.ID
		}
		return ""
	}
	group := func() string { return core.Untracked(cx, id) }
	snapshot := func() protocol.BotGroupMemorySnapshot {
		if s := app.Bots.GroupMemory.Get(); s != nil {
			return *s
		}
		return protocol.BotGroupMemorySnapshot{}
	}
	return phone.Column("bot-group-memory-tab",
		phoneDraft(cx, func() string { return locales.BotsGroupSharedMemoryTitle(cx) }, phone.Editor{TestID: "bot-group-memory-editor", Value: g.memDraft.Get, OnChange: g.memDraft.Set, Placeholder: func() string { return locales.BotsGroupMemoryPlaceholder(cx) }},
			phone.Button{TestID: "bot-group-memory-save", Text: func() string { return locales.ActionSave(cx) }, Disabled: func() bool { return !phone.Online(app) || g.memDraft.Get() == snapshot().SharedMemory }, OnPress: func() { app.Bots.SaveGroupMemory(group(), g.memDraft.GetUntracked()) }}),
		phoneFiles{
			title: "bot-group-files", name: "bot-group-file-name", body: "bot-group-file-content", save: "bot-group-file-save", add: "bot-group-file-add",
			edit: func(n string) string { return "bot-group-file-" + n }, remove: func(n string) string { return "bot-group-file-del-" + n },
			label: func() string { return locales.BotsGroupSharedFilesTitle(cx) }, nameHint: func() string { return locales.BotsGroupFileNamePlaceholder(cx) }, bodyHint: func() string { return locales.BotsGroupFileContentPlaceholder(cx) },
			empty: func() string { return locales.BotsGroupSharedFilesEmpty(cx) },
			files: func() []phoneFile {
				var out []phoneFile
				for _, f := range snapshot().Files {
					out = append(out, phoneFile{f.Name, f.Name, f.Content})
				}
				return out
			},
			write: func(n, body string) { app.Bots.WriteGroupFile(group(), n, body) }, delete: func(n string) { app.Bots.DeleteGroupFile(group(), n) },
		}.Render(cx, app),
	)
}

func botGroupPhoneSettings(cx *core.Scope, app *state.AppState, g botGroupPage) core.Node {
	return phone.Column("bot-group-members-panel",
		core.View{Style: core.Style{Padding: core.Edges{Top: 4, Right: phone.Inset, Left: phone.Inset}}, Children: []core.Node{botGroupProfileSection(cx, app, g.editName, g.editDesc, g.members, g.update)}},
		phone.SectionHeader(cx, func() string { return locales.BotsGroupMembers(cx) }, nil),
		core.View{Children: []core.Node{
			core.EachFunc(app.Bots.Bots.Get, func(b protocol.Bot) string { return b.ID }, equalBot, func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
				in := func() bool {
					open := app.Bots.SelectedGroup()
					return open != nil && slices.Contains(open.MemberBotIDs, item().ID)
				}
				return core.Group{phone.ActionRow{TestID: "bot-group-toggle-member-" + item().Handle, Leading: botAvatar(app, item, phone.AvatarQueue, nil), Text: func() string { return item().Name }, Checked: in, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { g.toggleMember(item().ID) }}, phone.Hairline(cx, 50)}
			}),
			phone.ActionRow{TestID: "bot-group-new-bot-btn", Icon: lucide.Plus, Text: func() string { return locales.BotsNewBot(cx) }, OnPress: func() { app.Bots.OpenNewBot("templates") }},
		}},
	)
}
