package screens

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BotGroupSenderDisplay(cx *core.Scope, senderType, senderName string) string {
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

type GroupMentionChoice struct {
	Key    string
	Handle string
	Title  string
	Detail string
	IsAll  bool
}

func ExtractTrailingMentionQuery(text string) (prefix string, query string, ok bool) {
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

// NewBotGroupPage is what a page of the open group keeps while it shows.
func NewBotGroupPage(cx *core.Scope, app *state.AppState) BotGroupPage {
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

	return BotGroupPage{Draft: draft, ReplyTo: replyTo, EditName: editName, EditDesc: editDesc, MemDraft: memDraft, Members: members, Active: activeSessions, NeedsYou: groupNeedsYouCount, Mention: appendMention, Send: sendGroup, Update: updateGroup, ToggleMember: toggleGroupMember}
}

func BotGroupConfirmDialog(cx *core.Scope, app *state.AppState, confirm *core.Signal[GroupConfirm], replyTo *core.Signal[*protocol.BotGroupMessage]) core.Node {
	return motion.AlertDialog{
		TestID: "bot-group-confirm-dialog",
		Open:   func() bool { return confirm.Get().Action != "" },
		TitleFunc: func() string {
			c := confirm.Get()
			if c.Action == "clear" {
				return locales.BotsGroupClearTitle(cx)
			}
			return locales.BotsDeleteTitle(cx, c.Name)
		},
		DescriptionFunc: func() string {
			c := confirm.Get()
			if c.Action == "clear" {
				return locales.BotsGroupClearDetail(cx, c.Name)
			}
			return locales.BotsGroupDeleteDetail(cx)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				confirm.Set(GroupConfirm{})
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirm.Set(GroupConfirm{}) }},
			{
				TestID: "bot-group-confirm-btn",
				TextFunc: func() string {
					if confirm.Get().Action == "clear" {
						return locales.BotsGroupClear(cx)
					}
					return locales.ActionDelete(cx)
				},
				Role: core.AlertDestructive,
				OnPress: func() {
					c := confirm.GetUntracked()
					confirm.Set(GroupConfirm{})
					switch c.Action {
					case "clear":
						app.Bots.ClearGroup(c.GroupID)
						replyTo.Set(nil)
					case "delete":
						app.Bots.DeleteGroup(c.GroupID)
					}
				},
			},
		},
	}
}

// GroupMentions are the members, and all of them, that the @ being typed at the end of text could name.
func GroupMentions(cx *core.Scope, draft string, members []protocol.Bot) []GroupMentionChoice {
	_, query, active := ExtractTrailingMentionQuery(draft)
	if !active {
		return nil
	}
	var out []GroupMentionChoice
	if query == "" || strings.Contains("all", query) || strings.Contains("everyone", query) {
		out = append(out, GroupMentionChoice{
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
			out = append(out, GroupMentionChoice{
				Key:    m.ID,
				Handle: m.Handle,
				Title:  fmt.Sprintf("%s (@%s)", m.Name, m.Handle),
				Detail: m.Purpose,
			})
		}
	}
	return out
}

// BotLabelForSession names the bot whose turn in a group ag runs (tracked).
func BotLabelForSession(app *state.AppState, ag protocol.SessionSnapshot) (name, handle string) {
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

// LatestTurnStream is what sessionID has written since the last message to it, and its last three tool calls (tracked).
func LatestTurnStream(app *state.AppState, sessionID string) (text string, tools []protocol.TimelineItem) {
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

func BotGroupItemStatusLabel(cx *core.Scope, st protocol.BotItemStatus) string {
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

// BotGroupProfileSection is the open group's settings: its name and description, routing, lead, handoffs and read-only.
func BotGroupProfileSection(cx *core.Scope, app *state.AppState, editName, editDesc *core.Signal[string], members *core.Memo[[]protocol.Bot], updateGroup func(func(*protocol.BotGroup))) core.Node {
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
