package pages

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	threadui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile/thread"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// botPhonePage is an open bot under its page header: the tabs and the one that shows.
func botPhonePage(cx *core.Scope, app *state.AppState, bot func() protocol.Bot, confirms screens.BotsConfirms) core.Node {
	tab := func(t state.BotTab, page func(*core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return app.Bots.ActiveTab.Get() == t }, Then: page}
	}
	return core.View{Style: phone.Fill, Children: []core.Node{
		botPhoneTabs(cx, app, bot),
		tab(state.BotTabHome, func(cx *core.Scope) core.Node { return botPhoneHome(cx, app, bot, confirms) }),
		tab(state.BotTabItems, func(cx *core.Scope) core.Node { return botPhoneItems(cx, app) }),
		tab(state.BotTabMemory, func(cx *core.Scope) core.Node { return botPhoneMemory(cx, app) }),
		tab(state.BotTabAccess, func(cx *core.Scope) core.Node { return botPhoneAccess(cx, app) }),
		botWorkerSheet(cx, app, confirms.Worker),
	}}
}

// botPhoneHome is a bot's conversation over the field that writes to it. What waits for an answer comes last, next to the field.
func botPhoneHome(cx *core.Scope, app *state.AppState, selected func() protocol.Bot, confirms screens.BotsConfirms) core.Node {
	draft := core.NewSignal(cx, "")
	messages := core.NewMemoFunc(cx, func() []botLine {
		if confirms.NewChat.Get() {
			return nil
		}
		return screens.LastOf(botLines(screens.BotRows(app, selected())), screens.BotMessagesShown)
	}, nil)
	session := func() *protocol.SessionSnapshot { return app.Bots.BotHomeSession(selected()) }
	request := sessionRequest(cx, app, func() []state.ControlRequest {
		if ag := session(); ag != nil {
			return sessionRequests(app, *ag)
		}
		return nil
	})
	workers := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot { return app.Bots.BotWorkers(selected().ID) }, nil)
	needsYou := core.NewMemoFunc(cx, func() []protocol.BotItem { return botItemsIn(app.Bots.Items.Get(), protocol.BotItemNeedsYou) }, nil)
	sheet := newBotItemSheet(cx)
	app.ReturnUnsent(cx, func() string { return state.UnsentToBot(selected().ID) }, draft, func(u state.Unsent) { confirms.NewChat.Set(u.NewChat) })

	// The conversation follows its newest message, as a chat does.
	end := &core.Ref{}
	cx.Effect(func() {
		busy := botSessionBusy(session())
		if len(messages.Get())+len(request())+len(needsYou.Get()) > 0 || busy {
			cx.Post(func() { end.ScrollToEnd(false) })
		}
	})
	off := func() bool { return !phone.Online(app) || strings.TrimSpace(draft.Get()) == "" }
	send := func() {
		text := strings.TrimSpace(draft.GetUntracked())
		if text == "" || core.Untracked(cx, off) {
			return
		}
		app.Bots.ChatWithOptions(core.Untracked(cx, selected).ID, text, confirms.NewChat.GetUntracked())
		confirms.NewChat.Set(false)
		draft.Set("")
	}

	list := phone.Column("bot-home-tab",
		core.Show{When: func() bool { return strings.TrimSpace(selected().Purpose) != "" }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(func() string { return strings.TrimSpace(selected().Purpose) }, phone.TypeBody.Merge(core.Style{Padding: core.Edges{Top: 6, Bottom: 4}}), phone.ColorsOf(cx).Muted, 4))
		}},
		core.Show{When: func() bool { return len(app.Bots.Suggestions.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "bot-suggestions-section", Children: []core.Node{
				phone.SectionHeader(cx, func() string { return locales.BotsLookAroundTitle(cx) }, nil),
				core.View{Children: []core.Node{core.EachFunc(app.Bots.Suggestions.Get, func(s protocol.BotSuggestion) string { return s.ID }, screens.EqualBotSuggestion, func(cx *core.Scope, item func() protocol.BotSuggestion, _ func() int) core.Node {
					return botSuggestion(cx, app, item)
				})}},
			}}
		}},
		core.Show{When: func() bool { return len(workers.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "bot-active-workers", Children: []core.Node{
				phone.SectionHeader(cx, func() string { return locales.BotsActiveWorkers(cx) }, func() string { return strconv.Itoa(len(workers.Get())) }),
				core.View{Children: []core.Node{core.EachFunc(workers.Get, func(a protocol.SessionSnapshot) string { return a.ID }, screens.EqualSessionSnapshot, func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
					return phone.Lined(cx, phone.Row{
						TestID: "bot-worker-row-" + item().ID,
						Avatar: orderui.BotAvatar(app, selected, 0, func() phone.Badge { return sessionBadge(item()) }),
						Title:  func() string { return item().Title },
						Detail: func() string { return screens.BotSessionStatusLabel(cx, item().Status) },
						OnPress: func() {
							app.OpenSession(item().ID)
						},
					})
				})}},
			}}
		}},
		core.Show{When: func() bool { return len(messages.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "bot-home-messages", Style: core.Style{Gap: 14, Padding: core.Edges{Top: 14, Right: phone.Inset, Bottom: 4, Left: phone.Inset}}, Children: []core.Node{
				core.EachFunc(messages.Get, botLine.key, equalBotLine, func(cx *core.Scope, item func() botLine, _ func() int) core.Node {
					if len(item().Work) > 0 {
						return threadui.WorkLine(cx, "bot-home-work", func() []protocol.TimelineRow { return item().Work })
					}
					return botPhoneMessage(cx, app, func() protocol.TimelineItem { return item().Row.Item })
				}),
			}}
		}},
		core.Show{When: func() bool { return botSessionBusy(session()) && len(request()) == 0 && !confirms.NewChat.Get() }, Then: func(cx *core.Scope) core.Node {
			return botWorkingLine(cx, func() string { return locales.BotsGroupThinking(cx) }, "bot-home-stop-btn", func() { app.Bots.StopSession(core.Untracked(cx, selected).HomeSessionID) }, phone.Inset)
		}},
		core.Show{When: func() bool { return len(needsYou.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "bot-needs-you-section", Children: []core.Node{
				phone.SectionHeader(cx, func() string { return locales.BotsNeedsYou(cx) }, func() string { return strconv.Itoa(len(needsYou.Get())) }),
				core.View{Children: []core.Node{core.EachFunc(needsYou.Get, func(it protocol.BotItem) string { return it.ID }, screens.EqualBotItem, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
					return botItemRow(cx, app, item, "bot-item-", sheet)
				})}},
			}}
		}},
		core.Show{When: func() bool { return len(request()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "bot-home-permissions", Style: core.Style{Gap: 10, Padding: core.Edges{Top: 14, Right: phone.Inset, Left: phone.Inset}}, Children: []core.Node{sessionCard(app, "bot-home-perm", request)}}
		}},
	)
	list.Ref = end
	return core.Group{
		list,
		botItemSheetOf(cx, app, sheet, app.Bots.Items.Get, "bot-item-"),
		phone.Composer{TestID: "bot-chat-input", SendID: "bot-chat-send-btn", Value: draft.Get, OnChange: draft.Set, OnSend: send, Placeholder: func() string { return locales.PhoneMessage(cx, selected().Name) }, SendLabel: func() string { return locales.BotsSendChat(cx) }, Disabled: func() bool { return !phone.Online(app) }},
	}
}

func sessionBadge(ag protocol.SessionSnapshot) phone.Badge {
	switch {
	case len(ag.PendingPermissions) > 0:
		return phone.Approve
	case ag.Status == protocol.SessionStatusError:
		return phone.Failed
	case botSessionBusy(&ag):
		return phone.Working
	}
	return phone.NoBadge
}

// sessionRequests are what session ag asks, as the request cards take them (tracked).
func sessionRequests(app *state.AppState, ag protocol.SessionSnapshot) []state.ControlRequest {
	host := app.ActiveHostID.Get()
	var out []state.ControlRequest
	for _, p := range ag.PendingPermissions {
		key := "permission:" + p.ID
		out = append(out, state.ControlRequest{Key: key, Kind: state.ControlPermission, Since: p.CreatedAt, Card: state.SlotCard{Origin: host, Key: key, Kind: state.SlotPermission, Session: ag, Permission: p, Since: p.CreatedAt}})
	}
	for _, q := range ag.PendingQuestions {
		key, kind := "question:"+q.ID, state.ControlQuestion
		if q.Kind == state.QuestionKindPlan {
			kind = state.ControlPlan
		}
		out = append(out, state.ControlRequest{Key: key, Kind: kind, Since: q.CreatedAt, Card: state.SlotCard{Origin: host, Key: key, Kind: state.SlotQuestion, Session: ag, Question: q, Since: q.CreatedAt}})
	}
	return out
}

// sessionRequest is the one of requests that shows, none when nothing is asked: the oldest, which stays after its answer while its outcome shows. The next one then comes up as a new card, which ignores the taps meant for the last.
func sessionRequest(cx *core.Scope, app *state.AppState, requests func() []state.ControlRequest) func() []state.ControlRequest {
	var shown []state.ControlRequest
	return core.NewMemoFunc(cx, func() []state.ControlRequest {
		all := requests()
		if len(shown) > 0 {
			if _, held := app.Control.Held(shown[0].Key); held {
				return shown
			}
		}
		shown = nil
		if len(all) > 0 {
			shown = []state.ControlRequest{slices.MinFunc(all, func(a, b state.ControlRequest) int { return a.Since.Compare(b.Since) })}
		}
		return shown
	}, nil).Get
}

// sessionCard answers request, which is sessionRequest's, in place, as a conversation does.
func sessionCard(app *state.AppState, id string, request func() []state.ControlRequest) core.Node {
	return core.EachFunc(request, func(r state.ControlRequest) string { return r.Key }, screens.EqualControlRequest, func(cx *core.Scope, r func() state.ControlRequest, _ func() int) core.Node {
		req := core.Untracked(cx, r)
		return phone.RequestCard{App: app, Request: req, Place: phone.InThread, TestID: id, OnOpen: func() { app.OpenSession(req.Card.Session.ID) }}
	})
}

// botSuggestion is something Look Around proposes, taken or dismissed in place.
func botSuggestion(cx *core.Scope, app *state.AppState, item func() protocol.BotSuggestion) core.Node {
	colors := phone.ColorsOf(cx)
	id := item().ID
	off := func() bool { return !phone.Online(app) }
	return core.Group{core.View{TestID: "bot-suggestion-" + id, Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Edges{Top: 11, Right: phone.Inset, Bottom: 12, Left: phone.Inset}}, Children: []core.Node{
		phone.Avatar{Name: func() string { return item().Title }, Logo: lucide.Lightbulb},
		core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
			phone.Label(func() string { return item().Title }, phone.TypeName, colors.Text, 0),
			phone.Label(func() string { return protocol.PlainMarkdown(item().Reason) }, phone.TypeBody, colors.Muted, 0),
			core.View{Style: core.Style{Margin: core.Edges{Top: 9}}, Children: []core.Node{phone.Buttons(
				phone.Button{TestID: "bot-suggestion-dismiss-" + id, Grow: true, Text: func() string { return locales.BotsSuggestionDismiss(cx) }, Disabled: off, OnPress: func() { app.Bots.DismissSuggestion(id) }},
				phone.Button{TestID: "bot-suggestion-accept-" + id, Kind: phone.Primary, Grow: true, Text: func() string { return locales.BotsSuggestionAccept(cx) }, Disabled: off, OnPress: func() { app.Bots.AcceptSuggestion(id) }},
			)}},
		}},
	}}, phone.Hairline(cx, phone.TextEdge)}
}

// botLine is a line of a bot's conversation: something said, or the Work the bot did between two of them.
type botLine struct {
	Row  protocol.TimelineRow
	Work []protocol.TimelineRow
}

func (l botLine) key() string {
	r := l.Row
	if len(l.Work) > 0 {
		r = l.Work[0]
	}
	return fmt.Sprintf("%d-%s", r.Sequence, r.Item.ID)
}

// botLines folds the tool calls that follow one another in rows into one line.
func botLines(rows []protocol.TimelineRow) []botLine {
	var out []botLine
	for _, r := range rows {
		n := len(out)
		switch {
		case r.Item.Type != protocol.TimelineToolCall:
			out = append(out, botLine{Row: r})
		case n > 0 && len(out[n-1].Work) > 0:
			out[n-1].Work = append(out[n-1].Work, r)
		default:
			out = append(out, botLine{Work: []protocol.TimelineRow{r}})
		}
	}
	return out
}

// botPhoneMessage is something said in a bot's conversation: the owner's at the right, the bot's across the page, and what it failed at or that its turn was cut short in one line.
func botPhoneMessage(cx *core.Scope, app *state.AppState, item func() protocol.TimelineItem) core.Node {
	colors := phone.ColorsOf(cx)
	switch item().Type {
	case protocol.TimelineUserMessage:
		return phoneBubble(cx, func() string { return screens.StripBotInternalContext(item().Text) })
	case protocol.TimelineError:
		return core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Top: 2}}, Children: []core.Node{theme.Icon(lucide.CircleAlert, 16, colors.Danger)}},
			phone.Label(func() string { return strings.TrimSpace(item().Text) }, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Danger, 0),
		}}
	case protocol.TimelineTurnInterrupted:
		return threadui.PhoneTurnInterrupted(cx, item)
	}
	return phoneMarkdown(cx, app, func() string { return strings.TrimSpace(item().Text) })
}

// phoneBubble is the owner's own message.
func phoneBubble(cx *core.Scope, text func() string) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{AlignSelf: core.AlignEnd, MaxWidth: core.Pt(300), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Padding: core.Symmetric(9, 14), BorderCurve: core.BorderCurveContinuous, CornerRadii: core.Corners{TopLeft: 20, TopRight: 20, BottomLeft: 20, BottomRight: 6}}, StyleFunc: theme.Filled(colors.Mine), Children: []core.Node{
		core.Text{ContentFunc: text, Style: phone.TypeBubble, StyleFunc: theme.Colored(colors.OnMine), Selectable: core.SelectableOn},
	}}
}

func phoneMarkdown(cx *core.Scope, app *state.AppState, text func() string) core.Node {
	return reading.Text(cx, app, ui.TextView{MarkdownFunc: text, Selectable: true, Styles: textview.Styles{textview.PartRoot: phone.TypeReading}})
}

// botWorkingLine says that a turn runs, and stops it.
func botWorkingLine(cx *core.Scope, text func() string, stopID string, stop func(), inset core.Points) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: inset, Right: 8}}, Children: []core.Node{
		ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Up},
		phone.Label(text, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 1),
		phone.DangerAction(cx, stopID, func() string { return locales.SessionStop(cx) }, nil, stop),
	}}
}

// botWorkerSheet gives a task to a worker of the open bot, in a worktree of its own.
func botWorkerSheet(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	prompt, project := core.NewSignal(cx, ""), core.NewSignal(cx, "")
	off := func() bool { return !phone.Online(app) || strings.TrimSpace(prompt.Get()) == "" }
	return phone.Sheet{TestID: "bot-worker-panel", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.BotsSpawnWorker(cx) }, Children: []core.Node{phone.Pad(10,
		core.Show{When: func() bool { return len(app.Projects.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return motion.Select[string]{TestID: "bot-worker-project", LabelFunc: func() string { return locales.ProjectsTitle(cx) }, Value: project.Get, OnChange: project.Set, Style: phoneSelect, OptionsFunc: func() []ui.Option[string] {
				opts := []ui.Option[string]{{Value: "", Label: "—"}}
				for _, p := range app.Projects.Get() {
					opts = append(opts, ui.Option[string]{Value: p.ID, Label: p.Name})
				}
				return opts
			}}
		}},
		phone.Field{TestID: "bot-worker-prompt", Value: prompt.Get, OnChange: prompt.Set, Multiline: true, Placeholder: func() string { return locales.BotsWorkerPromptPlaceholder(cx) }},
		phone.Button{TestID: "bot-worker-spawn-btn", Kind: phone.Primary, Text: func() string { return locales.BotsWorkerStart(cx) }, Busy: app.Bots.WorkerBusy.Get, Disabled: off, OnPress: func() {
			b := app.Bots.SelectedBot()
			if b == nil {
				return
			}
			app.Bots.SpawnWorker(protocol.BotWorkerSpawnRequest{BotID: b.ID, ProjectID: project.GetUntracked(), Prompt: strings.TrimSpace(prompt.GetUntracked())})
			prompt.Set("")
			open.Set(false)
		}},
	)}}
}

// phoneSelect sizes a choice between a form's fields as they are.
var phoneSelect = core.Style{MinHeight: core.Pt(phone.Target), Width: core.Pct(100), FontSize: 16, CornerRadius: 8}

func botItemsIn(all []protocol.BotItem, status protocol.BotItemStatus) []protocol.BotItem {
	var out []protocol.BotItem
	for _, it := range all {
		if it.Status == status {
			out = append(out, it)
		}
	}
	return out
}

// botPhoneItems is a bot's work items by status over the field that adds one.
func botPhoneItems(cx *core.Scope, app *state.AppState) core.Node {
	title, status := core.NewSignal(cx, ""), core.NewSignal(cx, string(protocol.BotItemPlanned))
	sheet := newBotItemSheet(cx)
	off := func() bool { return !phone.Online(app) || strings.TrimSpace(title.Get()) == "" }
	add := func() {
		b := app.Bots.SelectedBot()
		if b == nil || core.Untracked(cx, off) {
			return
		}
		app.Bots.UpsertItem(protocol.BotItem{BotID: b.ID, Title: strings.TrimSpace(title.GetUntracked()), Status: protocol.BotItemStatus(status.GetUntracked())})
		title.Set("")
	}
	return core.Group{
		core.Show{When: func() bool { return len(app.Bots.Items.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Column("bot-items-tab", botItemSections(cx, app, app.Bots.Items.Get, "bot-item-", sheet))
		}, Else: func(cx *core.Scope) core.Node {
			return phone.Empty(cx, "bot-items-tab", lucide.ListTodo, func() string { return locales.BotsNeedsYouEmpty(cx) }, nil)
		}},
		botItemSheetOf(cx, app, sheet, app.Bots.Items.Get, "bot-item-"),
		core.Show{When: func() bool { return strings.TrimSpace(title.Get()) != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Edges{Top: 4, Right: phone.Inset, Bottom: 8, Left: phone.Inset}, FlexShrink: core.NoShrink}, Children: []core.Node{
				motion.Select[string]{TestID: "bot-item-new-status", LabelFunc: func() string { return locales.WorkspaceStatusComment(cx) }, Value: status.Get, OnChange: status.Set, Style: phoneSelect, OptionsFunc: func() []ui.Option[string] {
					var opts []ui.Option[string]
					for _, st := range botItemOrder[:4] {
						opts = append(opts, ui.Option[string]{Value: string(st), Label: screens.BotGroupItemStatusLabel(cx, st)})
					}
					return opts
				}},
			}}
		}},
		phone.Dock(cx,
			phone.Field{TestID: "bot-item-new-title", Value: title.Get, OnChange: title.Set, OnSubmit: add, Placeholder: func() string { return locales.BotsCreateItemTitle(cx) }, Disabled: func() bool { return !phone.Online(app) }},
			phone.SendButton(cx, "bot-item-create-btn", func() string { return locales.BotsCreateItemAdd(cx) }, off, add)),
	}
}

// botItemOrder is the order of a list's sections, what waits for the owner first.
var botItemOrder = []protocol.BotItemStatus{protocol.BotItemNeedsYou, protocol.BotItemInProgress, protocol.BotItemWaiting, protocol.BotItemPlanned, protocol.BotItemClosed}

func botItemSections(cx *core.Scope, app *state.AppState, items func() []protocol.BotItem, prefix string, sheet botItemSheet) core.Node {
	var kids []core.Node
	for _, status := range botItemOrder {
		in := core.NewMemoFunc(cx, func() []protocol.BotItem { return botItemsIn(items(), status) }, nil)
		kids = append(kids, core.Show{When: func() bool { return len(in.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				phone.SectionHeader(cx, func() string { return screens.BotGroupItemStatusLabel(cx, status) }, func() string { return strconv.Itoa(len(in.Get())) }),
				core.View{Children: []core.Node{core.EachFunc(in.Get, func(it protocol.BotItem) string { return it.ID }, screens.EqualBotItem, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
					return botItemRow(cx, app, item, prefix, sheet)
				})}},
			}}
		}})
	}
	return core.View{Children: kids}
}

func botItemBadge(st protocol.BotItemStatus) phone.Badge {
	switch st {
	case protocol.BotItemNeedsYou:
		return phone.Question
	case protocol.BotItemInProgress:
		return phone.Working
	case protocol.BotItemClosed:
		return phone.Done
	}
	return phone.NoBadge
}

// botNamed is the bot with id, or one that says only that much.
func botNamed(app *state.AppState, id string) protocol.Bot {
	for _, b := range app.Bots.Bots.Get() {
		if b.ID == id {
			return b
		}
	}
	return protocol.Bot{ID: id}
}

// botItemRow is a work item. One that waits for the owner is answered in place with its suggested replies, or in its sheet.
func botItemRow(cx *core.Scope, app *state.AppState, item func() protocol.BotItem, prefix string, sheet botItemSheet) core.Node {
	colors := phone.ColorsOf(cx)
	id := item().ID
	waits := func() bool { return item().Status == protocol.BotItemNeedsYou }
	open := func() { sheet.show(id) }
	detail := func() string {
		it := item()
		if it.Status == protocol.BotItemWaiting && strings.TrimSpace(it.WaitReason) != "" {
			return strings.TrimSpace(it.WaitReason)
		}
		return protocol.PreviewText(protocol.PlainMarkdown(it.Summary))
	}
	row := phone.Row{
		TestID: prefix + id,
		Avatar: orderui.BotAvatar(app, func() protocol.Bot { return botNamed(app, item().BotID) }, 0, func() phone.Badge { return botItemBadge(item().Status) }),
		Title:  func() string { return item().Title },
		Place:  func() string { return "#" + strconv.Itoa(item().Number) },
		Detail: func() string {
			if d := detail(); d != "" {
				return d
			}
			return screens.BotGroupItemStatusLabel(cx, item().Status)
		},
		DetailTint: func() core.Color {
			switch {
			case detail() == "":
				return colors.Faint()
			case waits():
				return colors.Text()
			}
			return colors.Muted()
		},
		Roomy:   waits,
		OnPress: open,
		Below: core.Show{When: waits, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Edges{Bottom: 12}}, Children: []core.Node{
				core.Show{When: func() bool { return len(item().SuggestedReplies) > 0 }, Then: func(cx *core.Scope) core.Node { return botItemReplies(cx, app, item, prefix) }, Else: func(cx *core.Scope) core.Node {
					return phone.Buttons(phone.Button{TestID: prefix + "reply-open-" + id, Grow: true, Text: func() string { return locales.HomeReply(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: open})
				}},
			}}
		}},
	}
	return phone.Lined(cx, row)
}

func botItemReplies(cx *core.Scope, app *state.AppState, item func() protocol.BotItem, prefix string) core.Node {
	return phone.Buttons(core.Each(func() []string { return item().SuggestedReplies }, func(s string) string { return s }, func(cx *core.Scope, opt func() string, idx func() int) core.Node {
		return phone.Button{TestID: fmt.Sprintf("%sreply-chip-%s-%d", prefix, item().ID, idx()), Grow: true, Text: opt, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { app.Bots.ReplyItem(item().ID, opt()) }}
	}))
}

// botItemSheet is the item a list's sheet shows, which it keeps while it closes.
type botItemSheet struct {
	open *core.Signal[bool]
	id   *core.Signal[string]
}

func newBotItemSheet(cx *core.Scope) botItemSheet {
	return botItemSheet{open: core.NewSignal(cx, false), id: core.NewSignal(cx, "")}
}

func (s botItemSheet) show(id string) {
	s.id.Set(id)
	s.open.Set(true)
}

// botItemSheetOf shows a whole item, its comments, a reply and what can be done with it. A group's items are only answered and deleted, as on the desktop.
func botItemSheetOf(cx *core.Scope, app *state.AppState, sheet botItemSheet, items func() []protocol.BotItem, prefix string) core.Node {
	find := core.NewMemoFunc(cx, func() *protocol.BotItem {
		id := sheet.id.Get()
		for _, it := range items() {
			if it.ID == id {
				return &it
			}
		}
		return nil
	}, nil)
	item := func() protocol.BotItem {
		if it := find.Get(); it != nil {
			return *it
		}
		return protocol.BotItem{}
	}
	shut := func() { sheet.open.Set(false) }
	return phone.Sheet{TestID: prefix + "sheet", Open: func() bool { return sheet.open.Get() && find.Get() != nil }, OnClose: shut, Title: func() string { return item().Title }, NoTitle: true, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			if sheet.id.Get() == "" {
				return nil
			}
			return botItemDetail(cx, app, item, prefix, shut)
		}),
	}}
}

func botItemDetail(cx *core.Scope, app *state.AppState, item func() protocol.BotItem, prefix string, shut func()) core.Node {
	colors := phone.ColorsOf(cx)
	id := core.Untracked(cx, item).ID
	reply := core.NewSignal(cx, "")
	online := func() bool { return phone.Online(app) }
	off := func() bool { return !online() || strings.TrimSpace(reply.Get()) == "" }
	send := func() {
		if core.Untracked(cx, off) {
			return
		}
		app.Bots.ReplyItem(id, strings.TrimSpace(reply.GetUntracked()))
		reply.Set("")
		shut()
	}
	app.ReturnUnsent(cx, func() string { return state.UnsentToItem(id) }, reply, nil)
	text := func(of func() string, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return of() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(of, phone.TypeBody, tint, 0) }}
	}
	head := phone.Pad(6,
		core.Text{Role: core.RoleHeader, ContentFunc: func() string { return item().Title }, Style: phone.TypeName, StyleFunc: theme.Colored(colors.Text)},
		phone.Label(func() string {
			parts := []string{"#" + strconv.Itoa(item().Number), screens.BotGroupItemStatusLabel(cx, item().Status)}
			if name := botNamed(app, item().BotID).Name; name != "" {
				parts = append(parts, name)
			}
			return strings.Join(parts, " · ")
		}, phone.TypeMeta, colors.Faint, 2),
		text(func() string { return strings.TrimSpace(item().WaitReason) }, colors.Waiting),
		text(func() string { return protocol.PlainMarkdown(item().Summary) }, colors.Muted),
		core.EachFunc(func() []protocol.BotItemComment { return item().Comments }, func(c protocol.BotItemComment) string { return c.ID }, screens.EqualBotItemComment, func(cx *core.Scope, c func() protocol.BotItemComment, _ func() int) core.Node {
			return core.View{Style: core.Style{Padding: core.Edges{Top: 6}}, Children: []core.Node{
				phone.Label(func() string { return c().AuthorName }, phone.TypeSection, colors.Faint, 1),
				phone.Label(func() string { return c().Body }, phone.TypeBody, colors.Text, 0),
			}}
		}),
		core.Show{When: func() bool { return item().Status == protocol.BotItemNeedsYou }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 8}}, Children: []core.Node{
				core.Show{When: func() bool { return len(item().SuggestedReplies) > 0 }, Then: func(cx *core.Scope) core.Node { return botItemReplies(cx, app, item, prefix+"sheet-") }},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 8}, Children: []core.Node{
					phone.Field{TestID: prefix + "reply-input-" + id, Value: reply.Get, OnChange: reply.Set, OnSubmit: send, Multiline: true, Placeholder: func() string { return locales.BotsReplyPlaceholder(cx) }, Disabled: func() bool { return !online() }},
					phone.SendButton(cx, prefix+"reply-send-"+id, func() string { return locales.BotsSendReply(cx) }, off, send),
				}},
			}}
		}},
	)
	act := func(run func()) func() {
		return func() {
			shut()
			run()
		}
	}
	offline := func() bool { return !online() }
	remove := phone.ActionRow{TestID: prefix + "delete-" + id, Icon: lucide.Trash, Text: func() string { return locales.ActionDelete(cx) }, Danger: true, Disabled: offline, OnPress: act(func() { app.Bots.DeleteItem(id) })}
	kids := []core.Node{core.View{Style: core.Style{Height: core.Pt(8)}}, head, core.View{Style: core.Style{Height: core.Pt(8)}}}
	if prefix != "bot-item-" {
		return core.View{Children: append(kids, phone.Actions(cx, remove))}
	}
	others := core.NewMemoFunc(cx, func() []protocol.Bot {
		var out []protocol.Bot
		for _, b := range app.Bots.Bots.Get() {
			if b.ID != item().BotID {
				out = append(out, b)
			}
		}
		return out
	}, nil)
	live := func() bool { return item().Status != protocol.BotItemClosed }
	return core.View{Children: append(kids,
		phone.Actions(cx,
			phone.ActionRow{TestID: prefix + "reassign-owner-" + id, Icon: lucide.UserRound, Text: func() string { return locales.BotsReassignOwner(cx) }, Disabled: offline, OnPress: act(func() { app.Bots.ReassignItem(id, "owner", "", "") })},
			core.Show{When: live, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: prefix + "close-" + id, Icon: lucide.Check, Text: func() string { return locales.BotsCloseItem(cx) }, Disabled: offline, OnPress: act(func() {
					it := core.Untracked(cx, item)
					it.Status = protocol.BotItemClosed
					app.Bots.UpsertItem(it)
				})}
			}},
			remove,
		),
		core.Show{When: func() bool { return live() && len(others.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				phone.SectionHeader(cx, func() string { return strings.TrimRight(locales.BotsHandOffSelect(cx), ".") }, nil),
				core.View{Children: []core.Node{core.EachFunc(others.Get, func(b protocol.Bot) string { return b.ID }, screens.EqualBot, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
					return core.Group{phone.ActionRow{TestID: prefix + "handoff-" + id + "-" + b().Handle, Leading: orderui.BotAvatar(app, b, phone.AvatarQueue, nil), Text: func() string { return b().Name }, Value: func() string { return "@" + b().Handle }, Disabled: offline, OnPress: act(func() { app.Bots.ReassignItem(id, "bot", b().ID, "") })}, phone.Hairline(cx, 50)}
				})}},
			}}
		}},
	)}
}
