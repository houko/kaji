package screens

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func botGroupSenderDisplay(cx *core.Scope, senderType, senderName string) string {
	if senderType == "owner" || strings.EqualFold(strings.TrimSpace(senderName), "owner") {
		lang := strings.ToLower(i18n.Language(cx))
		if strings.HasPrefix(lang, "zh") {
			return "我"
		}
		if strings.HasPrefix(lang, "ja") {
			return "自分"
		}
		return "You"
	}
	return senderName
}

func botGroupRoutingLabel(cx *core.Scope, mode protocol.BotGroupRoutingMode) string {
	switch mode {
	case protocol.BotGroupRoutingAuto:
		return locales.BotsGroupRoutingAuto(cx)
	case protocol.BotGroupRoutingAll:
		return locales.BotsGroupRoutingAll(cx)
	case protocol.BotGroupRoutingMentionOnly:
		return locales.BotsGroupRoutingMentionOnly(cx)
	default:
		return locales.BotsGroupRoutingLead(cx)
	}
}

type groupMentionChoice struct {
	Key    string
	Handle string
	Title  string
	Detail string
	IsAll  bool
}

func extractTrailingMentionQuery(text string) (prefix string, query string, ok bool) {
	if text == "" {
		return "", "", false
	}
	last := text[len(text)-1]
	if last == ' ' || last == '\t' || last == '\n' || last == '\r' {
		return "", "", false
	}
	idx := strings.LastIndexByte(text, '@')
	if idx < 0 {
		return "", "", false
	}
	if idx > 0 {
		prev := text[idx-1]
		if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '.' || prev == '_' || prev == '%' || prev == '+' || prev == '-' {
			return "", "", false
		}
	}
	token := text[idx+1:]
	if strings.ContainsAny(token, " \t\n\r") {
		return "", "", false
	}
	return text[:idx], strings.ToLower(token), true
}

// newBotGroupPage is what a page of the open group keeps while it shows.
func newBotGroupPage(cx *core.Scope, app *state.AppState) botGroupPage {
	draft := core.NewSignal(cx, "")
	replyTo := core.NewSignalFunc(cx, (*protocol.BotGroupMessage)(nil), nil)
	editName := core.NewSignal(cx, "")
	editDesc := core.NewSignal(cx, "")
	memDraft := core.NewSignal(cx, "")
	lastSyncedGroupID := ""
	lastSyncedMem := ""

	cx.Effect(func() {
		g := app.Bots.SelectedGroup()
		if g == nil {
			lastSyncedGroupID = ""
			replyTo.Set(nil)
			return
		}
		if g.ID != lastSyncedGroupID {
			lastSyncedGroupID = g.ID
			editName.Set(g.Name)
			editDesc.Set(g.Description)
			replyTo.Set(nil)
			lastSyncedMem = ""
		}
	})

	cx.Effect(func() {
		snap := app.Bots.GroupMemory.Get()
		if snap == nil {
			return
		}
		if snap.SharedMemory != lastSyncedMem {
			lastSyncedMem = snap.SharedMemory
			memDraft.Set(snap.SharedMemory)
		}
	})

	app.ReturnUnsent(cx, func() string { return state.UnsentToGroup(app.Bots.SelectedGroupID.Get()) }, draft, func(u state.Unsent) {
		for _, m := range app.Bots.GroupMessages.GetUntracked() {
			if m.ID == u.ReplyToID {
				replyTo.Set(&m)
			}
		}
	})

	appendMention := func(handle string) {
		cur := strings.TrimRight(draft.GetUntracked(), " ")
		if cur == "" {
			draft.Set("@" + handle + " ")
		} else {
			draft.Set(cur + " @" + handle + " ")
		}
	}

	sendGroup := func() {
		g := app.Bots.SelectedGroup()
		txt := strings.TrimSpace(draft.GetUntracked())
		if g == nil || txt == "" || g.ReadOnly {
			return
		}
		replyID := ""
		if rt := replyTo.GetUntracked(); rt != nil {
			replyID = rt.ID
		}
		app.Bots.SendGroupMessage(g.ID, txt, replyID)
		draft.Set("")
		replyTo.Set(nil)
	}

	updateGroup := func(mutate func(*protocol.BotGroup)) {
		g := app.Bots.SelectedGroup()
		if g == nil {
			return
		}
		cp := *g
		cp.MemberBotIDs = append([]string(nil), g.MemberBotIDs...)
		mutate(&cp)
		app.Bots.UpdateGroup(cp)
	}

	toggleGroupMember := func(botID string) {
		updateGroup(func(cp *protocol.BotGroup) {
			if idx := slices.Index(cp.MemberBotIDs, botID); idx >= 0 {
				if len(cp.MemberBotIDs) <= 1 {
					return
				}
				cp.MemberBotIDs = slices.Delete(cp.MemberBotIDs, idx, idx+1)
				if cp.LeadBotID == botID {
					cp.LeadBotID = ""
				}
			} else {
				cp.MemberBotIDs = append(cp.MemberBotIDs, botID)
			}
		})
	}

	members := core.NewMemoFunc(cx, func() []protocol.Bot {
		g := app.Bots.SelectedGroup()
		if g == nil {
			return nil
		}
		all := app.Bots.Bots.Get()
		byID := make(map[string]protocol.Bot, len(all))
		for _, b := range all {
			byID[b.ID] = b
		}
		out := make([]protocol.Bot, 0, len(g.MemberBotIDs))
		for _, id := range g.MemberBotIDs {
			if b, ok := byID[id]; ok {
				out = append(out, b)
			}
		}
		return out
	}, nil)

	activeSessions := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		g := app.Bots.SelectedGroup()
		if g == nil {
			return nil
		}
		return app.Bots.GroupActiveSessions(g.ID)
	}, nil)

	groupNeedsYouCount := core.NewMemo(cx, func() int {
		n := 0
		for _, it := range app.Bots.GroupItems.Get() {
			if it.Status == protocol.BotItemNeedsYou {
				n++
			}
		}
		return n
	}).Get

	return botGroupPage{draft: draft, replyTo: replyTo, editName: editName, editDesc: editDesc, memDraft: memDraft, members: members, active: activeSessions, needsYou: groupNeedsYouCount, mention: appendMention, send: sendGroup, update: updateGroup, toggleMember: toggleGroupMember}
}

func botGroupScreen(cx *core.Scope, app *state.AppState, confirm *core.Signal[groupConfirm]) core.Node {
	colors := ui.ColorsOf(cx)
	page := newBotGroupPage(cx, app)
	fileName := core.NewSignal(cx, "")
	fileBody := core.NewSignal(cx, "")

	tabBtn := func(tab state.BotGroupTab, labelFn func() string, badgeFn func() int) core.Node {
		active := func() bool { return app.Bots.ActiveGroupTab.Get() == tab }
		return motion.Button{
			TestID:    "bot-group-tab-" + string(tab),
			LabelFunc: labelFn,
			OnPress: func(core.PressEvent) {
				app.Bots.ActiveGroupTab.Set(tab)
				if g := app.Bots.SelectedGroup(); g != nil {
					app.Bots.LoadGroupDetails(g.ID)
				}
			},
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        6,
				Padding:    core.Edges{Top: 8, Right: 12, Bottom: 9, Left: 12},
				Borders:    core.Edges{Bottom: 2},
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{
						Color:        colors.Text(),
						BorderColors: core.EdgeColors{Bottom: colors.Accent()},
					}
				}
				return core.Style{
					Color:        colors.Muted(),
					BorderColors: core.EdgeColors{Bottom: core.Transparent},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: labelFn,
					Style:       core.Style{FontSize: 13},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{FontWeight: core.FontWeightSemibold}
						}
						return core.Style{FontWeight: core.FontWeightMedium}
					},
				},
				core.Show{
					When: func() bool { return badgeFn != nil && badgeFn() > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:     core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 10},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return strconv.Itoa(badgeFn()) },
									Style:       core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.OnAccent),
								},
							},
						}
					},
				},
			},
		}
	}

	askConfirm := func(action string) {
		if g := app.Bots.SelectedGroup(); g != nil {
			confirm.Set(groupConfirm{action: action, groupID: g.ID, name: g.Name})
		}
	}

	return core.View{
		TestID: "bot-group-screen",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			botGroupConfirmDialog(cx, app, confirm, page.replyTo),
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 16, Bottom: 0}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(200)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													theme.Icon(lucide.Users, 18, colors.Accent),
													core.Text{
														TestID: "bot-group-header-name",
														ContentFunc: func() string {
															if g := app.Bots.SelectedGroup(); g != nil {
																return g.Name
															}
															return ""
														},
														Style:     core.Style{FontSize: 18, FontWeight: core.FontWeightSemibold},
														StyleFunc: theme.Colored(colors.Text),
													},
													motion.Badge{
														TestID: "bot-group-routing-badge",
														TextFunc: func() string {
															if g := app.Bots.SelectedGroup(); g != nil {
																return botGroupRoutingLabel(cx, g.EffectiveRoutingMode())
															}
															return ""
														},
													},
													core.Show{
														When: func() bool {
															g := app.Bots.SelectedGroup()
															return g != nil && g.ReadOnly
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Badge{
																TestID:   "bot-group-readonly-badge",
																TextFunc: func() string { return locales.BotsGroupReadOnlyLabel(cx) },
																Variant:  ui.BadgeWarn,
															}
														},
													},
												},
											},
											core.Show{
												When: func() bool {
													g := app.Bots.SelectedGroup()
													return g != nil && strings.TrimSpace(g.Description) != ""
												},
												Then: func(cx *core.Scope) core.Node {
													return core.Text{
														ContentFunc: func() string {
															if g := app.Bots.SelectedGroup(); g != nil {
																return g.Description
															}
															return ""
														},
														MaxLines:  2,
														Style:     core.Style{FontSize: 12.5},
														StyleFunc: theme.Colored(colors.Muted),
													}
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(page.active.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return motion.Action{
														TestID:   "bot-group-stop-btn",
														TextFunc: func() string { return locales.SessionStop(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															if g := app.Bots.SelectedGroup(); g != nil {
																app.Bots.StopGroup(g.ID)
															}
														},
													}
												},
											},
											motion.Action{
												TestID:   "bot-group-edit-members-btn",
												Icon:     lucide.Settings,
												TextFunc: func() string { return locales.BotsGroupSettings(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress: func() {
													if app.Bots.ActiveGroupTab.GetUntracked() == state.BotGroupTabSettings {
														app.Bots.ActiveGroupTab.Set(state.BotGroupTabChat)
													} else {
														app.Bots.ActiveGroupTab.Set(state.BotGroupTabSettings)
													}
												},
											},
											motion.IconButton{
												TestID:    "bot-group-clear-btn",
												Icon:      lucide.RefreshCw,
												LabelFunc: func() string { return locales.BotsGroupClear(cx) },
												OnPress:   func() { askConfirm("clear") },
											},
											motion.IconButton{
												TestID:    "bot-group-delete-btn",
												Icon:      lucide.Trash,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress:   func() { askConfirm("delete") },
											},
										},
									},
								},
							},
							// Clean Underline Tab Bar
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 2},
								Children: []core.Node{
									tabBtn(state.BotGroupTabChat, func() string { return locales.BotsGroupTabChat(cx) }, nil),
									tabBtn(state.BotGroupTabWork, func() string { return locales.BotsGroupTabWork(cx) }, page.needsYou),
									tabBtn(state.BotGroupTabMemory, func() string { return locales.BotsGroupTabMemory(cx) }, nil),
									tabBtn(state.BotGroupTabSettings, func() string { return locales.BotsGroupTabSettings(cx) }, nil),
								},
							},
						},
					},
				},
			},

			// Tab Content
			core.Show{
				When: func() bool { return app.Bots.ActiveGroupTab.Get() == state.BotGroupTabChat },
				Then: func(cx *core.Scope) core.Node {
					return botGroupChatTab(cx, app, page.draft, page.replyTo, page.members, page.active, page.mention, page.send)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Gap: 20, Padding: core.Edges{Top: 20, Right: 24, Bottom: 72, Left: 24}},
								Children: []core.Node{
									core.Show{
										When: func() bool { return app.Bots.ActiveGroupTab.Get() == state.BotGroupTabWork },
										Then: func(cx *core.Scope) core.Node { return botGroupWorkTab(cx, app) },
										Else: func(cx *core.Scope) core.Node {
											return core.Show{
												When: func() bool { return app.Bots.ActiveGroupTab.Get() == state.BotGroupTabMemory },
												Then: func(cx *core.Scope) core.Node {
													return botGroupMemoryTab(cx, app, page.memDraft, fileName, fileBody)
												},
												Else: func(cx *core.Scope) core.Node {
													return botGroupSettingsTab(cx, app, page.editName, page.editDesc, page.members, page.update, page.toggleMember)
												},
											}
										},
									},
								},
							},
						},
					}
				},
			},
		},
	}
}

func botGroupConfirmDialog(cx *core.Scope, app *state.AppState, confirm *core.Signal[groupConfirm], replyTo *core.Signal[*protocol.BotGroupMessage]) core.Node {
	return motion.AlertDialog{
		TestID: "bot-group-confirm-dialog",
		Open:   func() bool { return confirm.Get().action != "" },
		TitleFunc: func() string {
			c := confirm.Get()
			if c.action == "clear" {
				return locales.BotsGroupClearTitle(cx)
			}
			return locales.BotsDeleteTitle(cx, c.name)
		},
		DescriptionFunc: func() string {
			c := confirm.Get()
			if c.action == "clear" {
				return locales.BotsGroupClearDetail(cx, c.name)
			}
			return locales.BotsGroupDeleteDetail(cx)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				confirm.Set(groupConfirm{})
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirm.Set(groupConfirm{}) }},
			{
				TestID: "bot-group-confirm-btn",
				TextFunc: func() string {
					if confirm.Get().action == "clear" {
						return locales.BotsGroupClear(cx)
					}
					return locales.ActionDelete(cx)
				},
				Role: core.AlertDestructive,
				OnPress: func() {
					c := confirm.GetUntracked()
					confirm.Set(groupConfirm{})
					switch c.action {
					case "clear":
						app.Bots.ClearGroup(c.groupID)
						replyTo.Set(nil)
					case "delete":
						app.Bots.DeleteGroup(c.groupID)
					}
				},
			},
		},
	}
}

// groupMentions are the members, and all of them, that the @ being typed at the end of text could name.
func groupMentions(cx *core.Scope, draft string, members []protocol.Bot) []groupMentionChoice {
	_, query, active := extractTrailingMentionQuery(draft)
	if !active {
		return nil
	}
	var out []groupMentionChoice
	if query == "" || strings.Contains("all", query) || strings.Contains("everyone", query) {
		out = append(out, groupMentionChoice{
			Key:    "all",
			Handle: "all",
			Title:  locales.BotsGroupMentionAll(cx),
			Detail: locales.BotsGroupMentionAllDesc(cx),
			IsAll:  true,
		})
	}
	for _, m := range members {
		if m.Paused {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(m.Handle), query) || strings.Contains(strings.ToLower(m.Name), query) {
			out = append(out, groupMentionChoice{
				Key:    m.ID,
				Handle: m.Handle,
				Title:  fmt.Sprintf("%s (@%s)", m.Name, m.Handle),
				Detail: m.Purpose,
			})
		}
	}
	return out
}

// botLabelForSession names the bot whose turn in a group ag runs (tracked).
func botLabelForSession(app *state.AppState, ag protocol.SessionSnapshot) (name, handle string) {
	bid := ""
	if ag.Labels != nil {
		bid = ag.Labels["kaji.bot_id"]
		handle = ag.Labels["kaji.bot_handle"]
	}
	for _, b := range app.Bots.Bots.Get() {
		if b.ID == bid {
			return b.Name, b.Handle
		}
	}
	if handle != "" {
		return handle, handle
	}
	return ag.Title, ""
}

// latestTurnStream is what sessionID has written since the last message to it, and its last three tool calls (tracked).
func latestTurnStream(app *state.AppState, sessionID string) (text string, tools []protocol.TimelineItem) {
	rows := app.TimelineSignal(sessionID).Get()
	if len(rows) == 0 {
		return "", nil
	}
	start := 0
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineUserMessage {
			start = i + 1
			break
		}
	}
	var b strings.Builder
	for _, r := range rows[start:] {
		switch r.Item.Type {
		case protocol.TimelineAssistantMessage:
			b.WriteString(r.Item.Text)
		case protocol.TimelineToolCall:
			tools = append(tools, r.Item)
		}
	}
	if len(tools) > 3 {
		tools = tools[len(tools)-3:]
	}
	return strings.TrimSpace(b.String()), tools
}

func botGroupChatTab(
	cx *core.Scope,
	app *state.AppState,
	draft *core.Signal[string],
	replyTo *core.Signal[*protocol.BotGroupMessage],
	members *core.Memo[[]protocol.Bot],
	activeSessions *core.Memo[[]protocol.SessionSnapshot],
	appendMention func(string),
	sendGroup func(),
) core.Node {
	colors := ui.ColorsOf(cx)

	mentionSuggestions := core.NewMemoFunc(cx, func() []groupMentionChoice { return groupMentions(cx, draft.Get(), members.Get()) }, nil)

	applyMentionChoice := func(handle string) {
		prefix, _, ok := extractTrailingMentionQuery(draft.GetUntracked())
		if !ok {
			appendMention(handle)
			return
		}
		draft.Set(prefix + "@" + handle + " ")
	}

	return core.View{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Member Quick-Mention Strip (@all + each member with live spinner & Lead marker)
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 10, Bottom: 10}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						TestID: "bot-group-member-chips",
						Style:  core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							motion.Button{
								TestID:    "bot-group-mention-all",
								LabelFunc: func() string { return locales.BotsGroupMentionAll(cx) },
								OnPress:   func(core.PressEvent) { appendMention("all") },
								Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(3, 9), CornerRadius: 12, BorderWidth: 1},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Surface(), BorderColor: colors.Line(), Color: colors.Accent()}
								},
								Children: []core.Node{
									core.Text{ContentFunc: func() string { return locales.BotsGroupMentionAll(cx) }, Style: core.Style{FontSize: 11.5, FontWeight: core.FontWeightSemibold}},
								},
							},
							core.EachFunc(members.Get, func(b protocol.Bot) string { return b.ID }, equalBot,
								func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
									b0 := item()
									isLead := func() bool {
										g := app.Bots.SelectedGroup()
										return g != nil && g.LeadBotID == item().ID
									}
									isActive := func() bool {
										g := app.Bots.SelectedGroup()
										return g != nil && app.Bots.IsGroupBotActive(g.ID, item().ID)
									}
									return motion.Button{
										TestID: "bot-group-mention-" + b0.Handle,
										Label:  "@" + b0.Handle,
										OnPress: func(core.PressEvent) {
											appendMention(item().Handle)
										},
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(3, 9), CornerRadius: 12, BorderWidth: 1},
										StyleFunc: func() core.Style {
											if isActive() {
												return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
											}
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
										},
										Children: []core.Node{
											core.Show{
												When: isActive,
												Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 10} },
											},
											core.Text{
												ContentFunc: func() string { return "@" + item().Handle },
												Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium},
											},
											core.Show{
												When: isLead,
												Then: func(cx *core.Scope) core.Node {
													return core.Text{
														ContentFunc: func() string { return locales.BotsGroupLeadBadge(cx) },
														Style:       core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold},
														StyleFunc:   theme.Colored(colors.Accent),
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

			// Message Stream + Live Streaming Bot Turn Cards
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						TestID: "bot-group-messages",
						Style:  core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Top: 18, Right: 24, Bottom: 24, Left: 24}, Gap: 12},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(app.Bots.GroupMessages.Get()) == 0 && len(activeSessions.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Padding: core.Symmetric(28, 12), AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											theme.Icon(lucide.Users, 24, colors.Faint),
											core.Text{
												ContentFunc: func() string { return locales.BotsGroupEmpty(cx) },
												Style:       core.Style{FontSize: 13, TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(480)},
												StyleFunc:   theme.Colored(colors.Muted),
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 10},
										Children: []core.Node{
											core.EachFunc(app.Bots.GroupMessages.Get, func(m protocol.BotGroupMessage) string { return m.ID }, equalBotGroupMessage,
												func(cx *core.Scope, item func() protocol.BotGroupMessage, _ func() int) core.Node {
													m0 := item()
													if m0.SenderType == "system" {
														return core.View{
															TestID: "bot-group-msg-" + m0.ID,
															Style:  core.Style{Padding: core.Symmetric(7, 12), CornerRadius: 8, BorderWidth: 1},
															StyleFunc: func() core.Style {
																if item().IsError {
																	return core.Style{Background: colors.Surface(), BorderColor: colors.Danger()}
																}
																return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
															},
															Children: []core.Node{
																core.Text{
																	ContentFunc: func() string { return item().Content },
																	Style:       core.Style{FontSize: 12},
																	StyleFunc: func() core.Style {
																		if item().IsError {
																			return core.Style{Color: colors.Danger()}
																		}
																		return core.Style{Color: colors.Muted()}
																	},
																},
															},
														}
													}

													isOwner := m0.SenderType == "owner"
													return core.View{
														TestID: "bot-group-msg-" + m0.ID,
														Style:  core.Style{Direction: core.Row, Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 10},
														StyleFunc: func() core.Style {
															if isOwner {
																return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
															}
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
														},
														Children: []core.Node{
															core.Show{
																When: func() bool { return isOwner },
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style:     core.Style{Width: core.Pt(3), AlignSelf: core.AlignStretch, CornerRadius: 2, FlexShrink: core.NoShrink},
																		StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
																	}
																},
															},
															core.View{
																Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 6},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
																				Children: []core.Node{
																					core.Show{
																						When: func() bool { return !isOwner },
																						Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Bot, 13, colors.Accent) },
																					},
																					core.Text{
																						ContentFunc: func() string { return botGroupSenderDisplay(cx, item().SenderType, item().SenderName) },
																						Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
																						StyleFunc: func() core.Style {
																							if isOwner {
																								return core.Style{Color: colors.Text()}
																							}
																							return core.Style{Color: colors.Accent()}
																						},
																					},
																					core.Show{
																						When: func() bool { return item().SenderHandle != "" },
																						Then: func(cx *core.Scope) core.Node {
																							return core.Text{
																								ContentFunc: func() string { return "@" + item().SenderHandle },
																								Style:       core.Style{FontSize: 11.5},
																								StyleFunc:   theme.Colored(colors.Faint),
																							}
																						},
																					},
																					core.Show{
																						When: func() bool { return !isOwner && item().Hop >= 2 },
																						Then: func(cx *core.Scope) core.Node {
																							return motion.Badge{
																								TextFunc: func() string {
																									return fmt.Sprintf("%s #%d", locales.BotsGroupHandoffBadge(cx), item().Hop)
																								},
																							}
																						},
																					},
																					core.Show{
																						When: func() bool { return item().Provider != "" },
																						Then: func(cx *core.Scope) core.Node {
																							return core.Text{
																								ContentFunc: func() string {
																									m := item()
																									label := m.Provider
																									if p := app.ProviderByID(m.Provider); p != nil && p.Label != "" {
																										label = p.Label
																									}
																									if m.Model != "" {
																										return "· " + label + " / " + m.Model
																									}
																									return "· " + label
																								},
																								Style:     core.Style{FontSize: 11},
																								StyleFunc: theme.Colored(colors.Faint),
																							}
																						},
																					},
																					core.Show{
																						When: func() bool { return !item().CreatedAt.IsZero() },
																						Then: func(cx *core.Scope) core.Node {
																							return core.Text{
																								ContentFunc: func() string { return item().CreatedAt.Local().Format("15:04") },
																								Style:       core.Style{FontSize: 11},
																								StyleFunc:   theme.Colored(colors.Faint),
																							}
																						},
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					core.Show{
																						When: func() bool {
																							g := app.Bots.SelectedGroup()
																							return g == nil || !g.ReadOnly
																						},
																						Then: func(cx *core.Scope) core.Node {
																							return motion.Action{
																								TestID:   "bot-group-reply-" + m0.ID,
																								TextFunc: func() string { return locales.BotsGroupReplyAction(cx) },
																								Variant:  ui.ButtonGhost,
																								Size:     ui.SizeSmall,
																								OnPress: func() {
																									cp := item()
																									replyTo.Set(&cp)
																								},
																							}
																						},
																					},
																					core.Show{
																						When: func() bool { return !isOwner && item().SenderID != "" },
																						Then: func(cx *core.Scope) core.Node {
																							return motion.Action{
																								TestID:   "bot-group-continue-" + m0.ID,
																								Icon:     lucide.ArrowRight,
																								TextFunc: func() string { return locales.BotsGroupContinueDirect(cx) },
																								Variant:  ui.ButtonGhost,
																								Size:     ui.SizeSmall,
																								OnPress: func() {
																									if g := app.Bots.SelectedGroup(); g != nil {
																										app.Bots.ContinueWithBot(g.ID, item().SenderID, "")
																									}
																								},
																							}
																						},
																					},
																				},
																			},
																		},
																	},
																	core.Show{
																		When: func() bool { return strings.TrimSpace(item().ReplyToSnippet) != "" },
																		Then: func(cx *core.Scope) core.Node {
																			return core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(5, 8), CornerRadius: 6, Gap: 8},
																				StyleFunc: func() core.Style {
																					return core.Style{Background: colors.Surface()}
																				},
																				Children: []core.Node{
																					core.View{
																						Style:     core.Style{Width: core.Pt(2), Height: core.Pt(14), CornerRadius: 1, FlexShrink: core.NoShrink},
																						StyleFunc: func() core.Style { return core.Style{Background: colors.Faint()} },
																					},
																					core.Text{
																						ContentFunc: func() string {
																							m := item()
																							if m.ReplyToSender != "" {
																								return locales.BotsGroupReplyingTo(cx) + " " + botGroupSenderDisplay(cx, "", m.ReplyToSender) + ": " + m.ReplyToSnippet
																							}
																							return m.ReplyToSnippet
																						},
																						MaxLines:  1,
																						Style:     core.Style{FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																						StyleFunc: theme.Colored(colors.Muted),
																					},
																				},
																			}
																		},
																	},
																	ui.TextView{
																		MarkdownFunc: func() string { return item().Content },
																		StyleOf:      theme.CodeText(app),
																		Selectable:   true,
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

							// Live Streaming Active Bot Turn Cards
							core.Show{
								When: func() bool { return len(activeSessions.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "bot-group-live-turns",
										Style:  core.Style{Gap: 10},
										Children: []core.Node{
											core.EachFunc(activeSessions.Get, func(ag protocol.SessionSnapshot) string { return ag.ID }, equalSessionSnapshot,
												func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
													ag0 := item()
													return core.View{
														TestID: "bot-group-live-" + ag0.ID,
														Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0)},
																		Children: []core.Node{
																			theme.Icon(lucide.Bot, 14, colors.Accent),
																			core.Text{
																				ContentFunc: func() string {
																					name, _ := botLabelForSession(app, item())
																					return name
																				},
																				Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
																				StyleFunc: theme.Colored(colors.Accent),
																			},
																			core.Text{
																				ContentFunc: func() string {
																					_, handle := botLabelForSession(app, item())
																					if handle != "" {
																						return "@" + handle
																					}
																					return ""
																				},
																				Style:     core.Style{FontSize: 11.5},
																				StyleFunc: theme.Colored(colors.Faint),
																			},
																			ui.Spinner{Size: 11},
																			core.Text{
																				ContentFunc: func() string { return locales.BotsGroupThinking(cx) },
																				Style:       core.Style{FontSize: 11.5},
																				StyleFunc:   theme.Colored(colors.Muted),
																			},
																		},
																	},
																	motion.Action{
																		TestID:   "bot-group-live-stop-" + ag0.ID,
																		TextFunc: func() string { return locales.SessionStop(cx) },
																		Variant:  ui.ButtonSecondary,
																		Size:     ui.SizeSmall,
																		OnPress:  func() { app.Bots.StopSession(item().ID) },
																	},
																},
															},
															core.Show{
																When: func() bool { return len(item().PendingPermissions) > 0 },
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style: core.Style{Gap: 6},
																		Children: []core.Node{
																			core.EachFunc(func() []protocol.SessionPermissionRequest { return item().PendingPermissions },
																				func(p protocol.SessionPermissionRequest) string { return p.ID }, equalPermissionRequest,
																				func(cx *core.Scope, pItem func() protocol.SessionPermissionRequest, _ func() int) core.Node {
																					p0 := pItem()
																					return core.View{
																						TestID: "bot-group-perm-" + p0.ID,
																						Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
																						StyleFunc: func() core.Style {
																							return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
																						},
																						Children: []core.Node{
																							core.Text{
																								ContentFunc: func() string {
																									p := pItem()
																									if strings.TrimSpace(p.Command) != "" {
																										return p.ToolName + " · " + p.Command
																									}
																									if strings.TrimSpace(p.Description) != "" {
																										return p.ToolName + " · " + p.Description
																									}
																									return p.ToolName
																								},
																								Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
																								StyleFunc: theme.Colored(colors.Text),
																							},
																							core.View{
																								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
																								Children: []core.Node{
																									motion.Action{
																										TestID:   "bot-group-perm-allow-" + p0.ID,
																										TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
																										Variant:  ui.ButtonPrimary,
																										Size:     ui.SizeSmall,
																										OnPress:  func() { app.ResolvePermission(item().ID, pItem().ID, protocol.PermissionAllowOnce) },
																									},
																									motion.Action{
																										TestID:   "bot-group-perm-always-" + p0.ID,
																										TextFunc: func() string { return locales.PermissionAllowAlways(cx) },
																										Variant:  ui.ButtonSecondary,
																										Size:     ui.SizeSmall,
																										OnPress:  func() { app.ResolvePermission(item().ID, pItem().ID, protocol.PermissionAllowAlways) },
																									},
																									motion.Action{
																										TestID:   "bot-group-perm-deny-" + p0.ID,
																										TextFunc: func() string { return locales.PermissionDeny(cx) },
																										Variant:  ui.ButtonGhost,
																										Size:     ui.SizeSmall,
																										OnPress:  func() { app.DenyPermission(item().ID, pItem().ID, "") },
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
															core.Show{
																When: func() bool {
																	_, tools := latestTurnStream(app, item().ID)
																	return len(tools) > 0
																},
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style: core.Style{Gap: 4},
																		Children: []core.Node{
																			core.EachFunc(func() []protocol.TimelineItem {
																				_, tools := latestTurnStream(app, item().ID)
																				return tools
																			}, func(ti protocol.TimelineItem) string { return ti.ID }, equalTimelineItem,
																				func(cx *core.Scope, ti func() protocol.TimelineItem, _ func() int) core.Node {
																					return core.View{
																						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1},
																						StyleFunc: func() core.Style {
																							return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																						},
																						Children: []core.Node{
																							theme.Icon(lucide.Wrench, 11, colors.Faint),
																							core.Text{
																								ContentFunc: func() string { return ti().ToolName },
																								MaxLines:    1,
																								Style:       core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
																								StyleFunc:   theme.Colored(colors.Muted),
																							},
																							theme.ToolStatusMark(cx, ti),
																						},
																					}
																				}),
																		},
																	}
																},
															},
															core.Show{
																When: func() bool {
																	txt, _ := latestTurnStream(app, item().ID)
																	return txt != ""
																},
																Then: func(cx *core.Scope) core.Node {
																	return ui.TextView{
																		MarkdownFunc: func() string {
																			txt, _ := latestTurnStream(app, item().ID)
																			return txt
																		},
																		StyleOf:    theme.CodeText(app),
																		Selectable: true,
																	}
																},
															},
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
			},

			// Unified Bottom Composer (or Read-Only Archive Banner with Continue 1-on-1 shortcuts)
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 10, Bottom: 16}, Borders: core.Edges{Top: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 8},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									g := app.Bots.SelectedGroup()
									return g != nil && g.ReadOnly
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "bot-group-readonly-banner",
										Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsGroupReadOnlyBanner(cx) },
												Style:       core.Style{FontSize: 12.5},
												StyleFunc:   theme.Colored(colors.Muted),
											},
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
												Children: []core.Node{
													core.EachFunc(members.Get, func(b protocol.Bot) string { return b.ID }, equalBot,
														func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
															b0 := item()
															return motion.Action{
																TestID:   "bot-group-archive-continue-" + b0.Handle,
																Icon:     lucide.ArrowRight,
																TextFunc: func() string { return locales.BotsGroupContinueDirect(cx) + " · " + item().Name },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	if g := app.Bots.SelectedGroup(); g != nil {
																		app.Bots.ContinueWithBot(g.ID, item().ID, "")
																	}
																},
															}
														}),
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 8},
										Children: []core.Node{
											// Live @mention picker popup when typing @
											core.Show{
												When: func() bool { return len(mentionSuggestions.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														TestID: "bot-group-mention-popup",
														Style:  core.Style{Padding: core.All(6), CornerRadius: 10, BorderWidth: 1, Gap: 4},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
														},
														Children: []core.Node{
															core.Each(mentionSuggestions.Get, func(o groupMentionChoice) string { return o.Key },
																func(cx *core.Scope, item func() groupMentionChoice, _ func() int) core.Node {
																	o0 := item()
																	return motion.Button{
																		TestID:    "bot-group-mention-opt-" + o0.Handle,
																		LabelFunc: func() string { return item().Title },
																		OnPress:   func(core.PressEvent) { applyMentionChoice(item().Handle) },
																		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 7, Gap: 10},
																		StyleFunc: func() core.Style {
																			return core.Style{Background: colors.Inset(), Color: colors.Text()}
																		},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					core.Show{
																						When: func() bool { return item().IsAll },
																						Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Users, 13, colors.Accent) },
																						Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Bot, 13, colors.Accent) },
																					},
																					core.Text{
																						ContentFunc: func() string { return item().Title },
																						Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
																					},
																				},
																			},
																			core.Show{
																				When: func() bool { return strings.TrimSpace(item().Detail) != "" },
																				Then: func(cx *core.Scope) core.Node {
																					return core.Text{
																						ContentFunc: func() string { return item().Detail },
																						MaxLines:    1,
																						Style:       core.Style{FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1), TextAlign: core.TextAlignEnd},
																						StyleFunc:   theme.Colored(colors.Faint),
																					}
																				},
																			},
																		},
																	}
																}),
														},
													}
												},
											},
											// Unified bordered composer card
											core.View{
												Style: core.Style{Padding: core.All(10), CornerRadius: 10, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													motion.Reveal{
														When: func() bool { return replyTo.Get() != nil },
														Then: func(cx *core.Scope) core.Node {
															return core.View{
																TestID: "bot-group-reply-banner",
																Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(5, 8), CornerRadius: 6, Gap: 8},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Surface()}
																},
																Children: []core.Node{
																	core.View{
																		Style:     core.Style{Width: core.Pt(3), Height: core.Pt(16), CornerRadius: 2, FlexShrink: core.NoShrink},
																		StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
																	},
																	core.Text{
																		ContentFunc: func() string {
																			rt := replyTo.Get()
																			if rt == nil {
																				return ""
																			}
																			return locales.BotsGroupReplyingTo(cx) + " " + botGroupSenderDisplay(cx, rt.SenderType, rt.SenderName) + ": " + protocol.PreviewText(protocol.PlainMarkdown(rt.Content))
																		},
																		MaxLines:  1,
																		Style:     core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																		StyleFunc: theme.Colored(colors.Muted),
																	},
																	motion.IconButton{
																		TestID:    "bot-group-reply-clear",
																		Icon:      lucide.X,
																		LabelFunc: func() string { return locales.ActionCancel(cx) },
																		OnPress:   func() { replyTo.Set(nil) },
																	},
																},
															}
														},
													},
													motion.Input{
														TestID:          "bot-group-composer",
														Value:           draft.Get,
														OnChange:        draft.Set,
														OnSubmit:        func(string) { sendGroup() },
														PlaceholderFunc: func() string { return locales.BotsGroupComposerPlaceholder(cx) },
													},
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string {
																	if g := app.Bots.SelectedGroup(); g != nil {
																		return botGroupRoutingLabel(cx, g.EffectiveRoutingMode())
																	}
																	return ""
																},
																Style:     core.Style{FontSize: 11.5},
																StyleFunc: theme.Colored(colors.Faint),
															},
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
																Children: []core.Node{
																	motion.Action{
																		TestID:   "bot-group-send-btn",
																		TextFunc: func() string { return locales.BotsSendChat(cx) },
																		Variant:  ui.ButtonPrimary,
																		Size:     ui.SizeSmall,
																		OnPress:  sendGroup,
																	},
																},
															},
														},
													},
												},
											},
										},
									}
								},
							},
						},
					},
				},
			},
		},
	}
}

func botGroupItemStatusLabel(cx *core.Scope, st protocol.BotItemStatus) string {
	switch st {
	case protocol.BotItemNeedsYou:
		return locales.BotsNeedsYou(cx)
	case protocol.BotItemInProgress:
		return locales.BotsInProgress(cx)
	case protocol.BotItemWaiting:
		return locales.BotsWaiting(cx)
	case protocol.BotItemPlanned:
		return locales.BotsPlanned(cx)
	case protocol.BotItemClosed:
		return locales.BotsClosed(cx)
	default:
		return string(st)
	}
}

func botGroupWorkTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "bot-group-work-tab",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(app.Bots.GroupItems.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(28, 12), AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							theme.Icon(lucide.ListTodo, 22, colors.Faint),
							core.Text{
								ContentFunc: func() string { return locales.BotsGroupWorkEmpty(cx) },
								Style:       core.Style{FontSize: 13, TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(460)},
								StyleFunc:   theme.Colored(colors.Muted),
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					botNames := core.NewMemoFunc(cx, func() map[string]string {
						all := app.Bots.Bots.Get()
						m := make(map[string]string, len(all))
						for _, b := range all {
							m[b.ID] = b.Name
						}
						return m
					}, nil)
					return core.View{
						Style: core.Style{Gap: 10},
						Children: []core.Node{
							core.EachFunc(app.Bots.GroupItems.Get, func(it protocol.BotItem) string { return it.ID }, equalBotItem,
								func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
									it0 := item()
									replyDraft := core.NewSignal(cx, "")
									botNameForItem := func(botID string) string {
										return botNames.Get()[botID]
									}
									app.ReturnUnsent(cx, func() string { return state.UnsentToItem(it0.ID) }, replyDraft, nil)
									return core.View{
										TestID: "bot-group-item-" + it0.ID,
										Style:  core.Style{Padding: core.All(14), CornerRadius: 10, BorderWidth: 1, Gap: 8},
										StyleFunc: func() core.Style {
											if item().Status == protocol.BotItemNeedsYou {
												return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
											}
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return fmt.Sprintf("#%d %s", item().Number, item().Title) },
																Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
																StyleFunc:   theme.Colored(colors.Text),
															},
															motion.Badge{
																TextFunc: func() string { return botGroupItemStatusLabel(cx, item().Status) },
															},
															core.Show{
																When: func() bool { return botNameForItem(item().BotID) != "" },
																Then: func(cx *core.Scope) core.Node {
																	return core.Text{
																		ContentFunc: func() string { return botNameForItem(item().BotID) },
																		Style:       core.Style{FontSize: 11.5},
																		StyleFunc:   theme.Colored(colors.Faint),
																	}
																},
															},
														},
													},
													motion.IconButton{
														TestID:    "bot-group-item-delete-" + it0.ID,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress:   func() { app.Bots.DeleteItem(item().ID) },
													},
												},
											},
											core.Show{
												When: func() bool { return strings.TrimSpace(item().Summary) != "" },
												Then: func(cx *core.Scope) core.Node {
													return core.Text{
														ContentFunc: func() string { return protocol.PlainMarkdown(item().Summary) },
														Style:       core.Style{FontSize: 12.5},
														StyleFunc:   theme.Colored(colors.Muted),
													}
												},
											},
											core.Show{
												When: func() bool { return item().Status == protocol.BotItemNeedsYou },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Gap: 8},
														Children: []core.Node{
															core.Show{
																When: func() bool { return len(item().SuggestedReplies) > 0 },
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
																		Children: []core.Node{
																			core.Each(func() []string { return item().SuggestedReplies }, func(s string) string { return s },
																				func(cx *core.Scope, chip func() string, _ func() int) core.Node {
																					return motion.Action{
																						TextFunc: chip,
																						Variant:  ui.ButtonSecondary,
																						Size:     ui.SizeSmall,
																						OnPress:  func() { app.Bots.ReplyItem(item().ID, chip()) },
																					}
																				}),
																		},
																	}
																},
															},
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
																		Children: []core.Node{
																			motion.Input{
																				Value:           replyDraft.Get,
																				OnChange:        replyDraft.Set,
																				PlaceholderFunc: func() string { return locales.BotsReplyPlaceholder(cx) },
																				OnSubmit: func(string) {
																					if txt := strings.TrimSpace(replyDraft.GetUntracked()); txt != "" {
																						app.Bots.ReplyItem(item().ID, txt)
																						replyDraft.Set("")
																					}
																				},
																			},
																		},
																	},
																	motion.Action{
																		TextFunc: func() string { return locales.BotsSendReply(cx) },
																		Variant:  ui.ButtonPrimary,
																		Size:     ui.SizeSmall,
																		OnPress: func() {
																			if txt := strings.TrimSpace(replyDraft.GetUntracked()); txt != "" {
																				app.Bots.ReplyItem(item().ID, txt)
																				replyDraft.Set("")
																			}
																		},
																	},
																},
															},
														},
													}
												},
											},
										},
									}
								}),
						},
					}
				},
			},
		},
	}
}

func botGroupMemoryTab(
	cx *core.Scope,
	app *state.AppState,
	memDraft *core.Signal[string],
	fileName *core.Signal[string],
	fileBody *core.Signal[string],
) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "bot-group-memory-tab",
		Style:  core.Style{Gap: 18},
		Children: []core.Node{
			// Shared group workspace directory pill; a phone has no access to the folder.
			core.Show{
				When: func() bool {
					if cx.Env().Idiom() == core.IdiomPhone {
						return false
					}
					g := app.Bots.SelectedGroup()
					return g != nil && strings.TrimSpace(g.Dir) != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 12), CornerRadius: 8, BorderWidth: 1, Gap: 8},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if g := app.Bots.SelectedGroup(); g != nil {
										return locales.BotsGroupFolderLabel(cx) + ": " + g.Dir
									}
									return ""
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1)},
								StyleFunc: theme.Colored(colors.Muted),
							},
							motion.IconButton{
								TestID:    "bot-group-copy-dir",
								Icon:      lucide.Copy,
								LabelFunc: func() string { return locales.ActionCopy(cx) },
								OnPress: func() {
									if g := app.Bots.SelectedGroup(); g != nil && g.Dir != "" {
										cx.SetClipboard(g.Dir)
									}
								},
							},
						},
					}
				},
			},

			// Shared Group Memory Editor (SHARED_MEMORY.md)
			core.View{
				Style: core.Style{Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsGroupSharedMemoryTitle(cx) },
								Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold},
								StyleFunc:   theme.Colored(colors.Text),
							},
							motion.Action{
								TestID:   "bot-group-memory-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if g := app.Bots.SelectedGroup(); g != nil {
										app.Bots.SaveGroupMemory(g.ID, memDraft.GetUntracked())
									}
								},
							},
						},
					},
					motion.Input{
						TestID:          "bot-group-memory-editor",
						Value:           memDraft.Get,
						OnChange:        memDraft.Set,
						Multiline:       true,
						Style:           core.Style{Height: core.Pt(160), FontFamily: ui.Mono},
						LabelFunc:       func() string { return locales.BotsGroupSharedMemoryTitle(cx) },
						PlaceholderFunc: func() string { return locales.BotsGroupMemoryPlaceholder(cx) },
					},
				},
			},

			// Shared Files / Pages in Group Workspace
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.BotsGroupSharedFilesTitle(cx) },
						Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Text),
					},
					core.Show{
						When: func() bool {
							snap := app.Bots.GroupMemory.Get()
							return snap == nil || len(snap.Files) == 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsGroupSharedFilesEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.Each(func() []protocol.BotGroupFile {
										if snap := app.Bots.GroupMemory.Get(); snap != nil {
											return snap.Files
										}
										return nil
									}, func(f protocol.BotGroupFile) string { return f.Name },
										func(cx *core.Scope, item func() protocol.BotGroupFile, _ func() int) core.Node {
											f0 := item()
											return core.View{
												TestID: "bot-group-file-" + f0.Name,
												Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1, Gap: 10},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(0), Width: core.Pct(100), AlignItems: core.AlignStretch},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return item().Name },
																Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono},
																StyleFunc:   theme.Colored(colors.Text),
															},
															core.Show{
																When: func() bool { return strings.TrimSpace(item().Content) != "" },
																Then: func(cx *core.Scope) core.Node {
																	return core.Text{
																		ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().Content)) },
																		MaxLines:    2,
																		Style:       core.Style{FontSize: 12},
																		StyleFunc:   theme.Colored(colors.Muted),
																	}
																},
															},
														},
													},
													motion.IconButton{
														TestID:    "bot-group-file-del-" + f0.Name,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															if g := app.Bots.SelectedGroup(); g != nil {
																app.Bots.DeleteGroupFile(g.ID, item().Name)
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(160)},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-group-file-name",
										Value:           fileName.Get,
										OnChange:        fileName.Set,
										PlaceholderFunc: func() string { return locales.BotsGroupFileNamePlaceholder(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(200)},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-group-file-content",
										Value:           fileBody.Get,
										OnChange:        fileBody.Set,
										PlaceholderFunc: func() string { return locales.BotsGroupFileContentPlaceholder(cx) },
									},
								},
							},
							motion.Action{
								TestID:   "bot-group-file-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									g := app.Bots.SelectedGroup()
									name := strings.TrimSpace(fileName.GetUntracked())
									if g == nil || name == "" {
										return
									}
									app.Bots.WriteGroupFile(g.ID, name, fileBody.GetUntracked())
									fileName.Set("")
									fileBody.Set("")
								},
							},
						},
					},
				},
			},
		},
	}
}

// botGroupProfileSection is the open group's settings: its name and description, routing, lead, handoffs and read-only.
func botGroupProfileSection(cx *core.Scope, app *state.AppState, editName, editDesc *core.Signal[string], members *core.Memo[[]protocol.Bot], updateGroup func(func(*protocol.BotGroup))) core.Node {
	return motion.FormSection{
		TitleFunc: func() string { return locales.BotsGroupSettings(cx) },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 14)},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-group-settings-name",
								Value:           editName.Get,
								OnChange:        editName.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 2, MinWidth: core.Pt(220)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-group-settings-desc",
								Value:           editDesc.Get,
								OnChange:        editDesc.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
							},
						},
					},
					motion.Action{
						TestID:   "bot-group-settings-save",
						TextFunc: func() string { return locales.ActionSave(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							name := strings.TrimSpace(editName.GetUntracked())
							if name == "" {
								return
							}
							updateGroup(func(cp *protocol.BotGroup) {
								cp.Name = name
								cp.Description = strings.TrimSpace(editDesc.GetUntracked())
							})
						},
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsGroupRoutingLabel(cx) },
				Control: motion.Select[string]{
					TestID: "bot-group-routing-select",
					Value: func() string {
						if g := app.Bots.SelectedGroup(); g != nil {
							return string(g.EffectiveRoutingMode())
						}
						return string(protocol.BotGroupRoutingLead)
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: string(protocol.BotGroupRoutingAuto), Label: locales.BotsGroupRoutingAuto(cx)},
							{Value: string(protocol.BotGroupRoutingLead), Label: locales.BotsGroupRoutingLead(cx)},
							{Value: string(protocol.BotGroupRoutingAll), Label: locales.BotsGroupRoutingAll(cx)},
							{Value: string(protocol.BotGroupRoutingMentionOnly), Label: locales.BotsGroupRoutingMentionOnly(cx)},
						}
					},
					OnChange: func(v string) {
						updateGroup(func(cp *protocol.BotGroup) {
							cp.RoutingMode = protocol.BotGroupRoutingMode(v)
						})
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsGroupLeadLabel(cx) },
				Control: motion.Select[string]{
					TestID: "bot-group-lead-select",
					Value: func() string {
						if g := app.Bots.SelectedGroup(); g != nil {
							return g.LeadBotID
						}
						return ""
					},
					OptionsFunc: func() []ui.Option[string] {
						opts := []ui.Option[string]{{Value: "", Label: locales.BotsGroupLeadAuto(cx)}}
						for _, m := range members.Get() {
							opts = append(opts, ui.Option[string]{Value: m.ID, Label: fmt.Sprintf("%s (@%s)", m.Name, m.Handle)})
						}
						return opts
					},
					OnChange: func(v string) {
						updateGroup(func(cp *protocol.BotGroup) {
							cp.LeadBotID = v
						})
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsGroupMaxHopsLabel(cx) },
				Control: motion.Select[string]{
					TestID: "bot-group-max-hops-select",
					Value: func() string {
						if g := app.Bots.SelectedGroup(); g != nil {
							if g.DisableAutoHandoff {
								return "0"
							}
							return strconv.Itoa(g.EffectiveMaxAutoHops())
						}
						return "4"
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: "0", Label: locales.BotsGroupHandoffsOff(cx)},
							{Value: "2", Label: "2"},
							{Value: "4", Label: "4"},
							{Value: "6", Label: "6"},
							{Value: "8", Label: "8"},
						}
					},
					OnChange: func(v string) {
						updateGroup(func(cp *protocol.BotGroup) {
							if v == "0" {
								cp.DisableAutoHandoff = true
								cp.MaxAutoHops = 0
								return
							}
							cp.DisableAutoHandoff = false
							if n, err := strconv.Atoi(v); err == nil && n > 0 {
								cp.MaxAutoHops = n
							}
						})
					},
				},
			},
			motion.FormRow{
				TitleFunc:  func() string { return locales.BotsGroupReadOnlyLabel(cx) },
				DetailFunc: func() string { return locales.BotsGroupReadOnlyDetail(cx) },
				Control: motion.Switch{
					TestID: "bot-group-readonly-switch",
					Checked: func() bool {
						if g := app.Bots.SelectedGroup(); g != nil {
							return g.ReadOnly
						}
						return false
					},
					OnChange: func(v bool) {
						updateGroup(func(cp *protocol.BotGroup) {
							cp.ReadOnly = v
						})
					},
				},
			},
		},
	}
}

func botGroupSettingsTab(
	cx *core.Scope,
	app *state.AppState,
	editName *core.Signal[string],
	editDesc *core.Signal[string],
	members *core.Memo[[]protocol.Bot],
	updateGroup func(func(*protocol.BotGroup)),
	toggleGroupMember func(string),
) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "bot-group-members-panel",
		Style:  core.Style{Gap: 18},
		Children: []core.Node{
			botGroupProfileSection(cx, app, editName, editDesc, members, updateGroup),

			// Members Management
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsGroupMembers(cx) },
								Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold},
								StyleFunc:   theme.Colored(colors.Text),
							},
							motion.Action{
								TestID:   "bot-group-new-bot-btn",
								Icon:     lucide.Plus,
								TextFunc: func() string { return locales.BotsNewBot(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.OpenNewBot("templates") },
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
						Children: []core.Node{
							core.EachFunc(app.Bots.Bots.Get, func(b protocol.Bot) string { return b.ID }, equalBot,
								func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
									b0 := item()
									inGroup := func() bool {
										g := app.Bots.SelectedGroup()
										return g != nil && slices.Contains(g.MemberBotIDs, item().ID)
									}
									return motion.Button{
										TestID:    "bot-group-toggle-member-" + b0.Handle,
										LabelFunc: func() string { return "@" + item().Handle },
										OnPress:   func(core.PressEvent) { toggleGroupMember(item().ID) },
										Style:     core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 10, BorderWidth: 1},
										StyleFunc: func() core.Style {
											if inGroup() {
												return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
											}
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													if inGroup() {
														return "✓ " + item().Name + " (@" + item().Handle + ")"
													}
													return "+ " + item().Name + " (@" + item().Handle + ")"
												},
												Style: core.Style{FontSize: 12.5},
											},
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
