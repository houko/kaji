package thread

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// earlierShown is how many finished orders head a conversation before the rest folds.
const earlierShown = 3

// finishedOrders are the orders person did before the one of mission, the latest last.
func finishedOrders(items []protocol.BotItem, person, mission string) []protocol.BotItem {
	if person == "" {
		return nil
	}
	var out []protocol.BotItem
	for _, it := range items {
		if it.Studio != nil && it.Status == protocol.BotItemClosed && it.ID != mission && it.StudioEmployeeID(0) == person {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.BotItem) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
	return out
}

// earlierWork heads the conversation with a person by what they finished before, once its start shows.
func (t *phoneThread) earlierWork(cx *core.Scope) core.Node {
	app, colors := t.App, t.colors
	all := core.NewSignal(cx, false)
	orders := core.NewMemoFunc(cx, func() []protocol.BotItem {
		studio := app.Shell.Studio.Get()
		if v := t.View.Get(); studio == nil || v != nil && v.HasOlder.Get() {
			return nil
		}
		r := threadRow(app)
		return finishedOrders(studio.Items(), r.Staff.ID, r.Mission.ID)
	}, nil).Get
	folded := func() int {
		if n := len(orders()); n > earlierShown && !all.Get() {
			return n - earlierShown
		}
		return 0
	}
	line := func(cx *core.Scope, id string, icon phone.Icon, tint func() core.Color, text, value func() string, press func()) core.Node {
		return core.View{Children: []core.Node{threadLine{TestID: id, Icon: icon, Tint: tint, Text: text, Value: value, OnPress: press}, phone.HairlineAt(cx, func() core.Points { return 0 })}}
	}
	return core.Show{When: func() bool { return len(orders()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "thread-earlier", Children: []core.Node{
			core.Show{When: func() bool { return folded() > 0 }, Then: func(cx *core.Scope) core.Node {
				return line(cx, "thread-earlier-more", lucide.RotateCcwClock, colors.Muted, func() string { return locales.PhThreadEarlier(cx, folded()) }, nil, func() { all.Set(true) })
			}},
			core.EachFunc(func() []protocol.BotItem { return orders()[folded():] }, func(it protocol.BotItem) string { return it.ID }, workspace.EqualBotItem, func(cx *core.Scope, it func() protocol.BotItem, _ func() int) core.Node {
				id := core.Untracked(cx, it).ID
				return line(cx, "thread-earlier-order", lucide.CircleCheck, colors.Up, func() string { return it().Title }, func() string {
					at := it().UpdatedAt
					switch workspace.DaysAgo(cx.WallTime(), at) {
					case 0:
						return locales.PhThreadAcceptedToday(cx)
					case 1:
						return locales.PhThreadAcceptedYesterday(cx)
					}
					return locales.PhThreadAcceptedOn(cx, fmt.Sprintf("%d/%d", int(at.Local().Month()), at.Local().Day()))
				}, func() { app.Shell.OpenStudioOrder(id) })
			}),
		}}
	}}
}

// pending are the messages on their way: those the host has not got yet, and those that wait for the turn to end. Each opens what can still be done about it.
func (t *phoneThread) pending(cx *core.Scope) core.Node {
	app := t.App
	owner := func() string { return t.SessionID() }
	queued := func() []protocol.QueuedMessage {
		if a := t.Session(); a != nil {
			return a.QueuedMessages
		}
		return nil
	}
	recovered := func() []state.ComposerDraftEntry {
		return app.Chat.Recovered(app.ActiveHostID.Get() + "/session:" + owner())
	}
	return core.Group{
		core.Show{When: func() bool { return owner() != "" && len(recovered()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return threadLine{TestID: "queue-recovered", Icon: lucide.Undo2, Tint: t.colors.Muted, Text: func() string {
				if r := recovered(); len(r) > 0 {
					return locales.QueueRecovered(cx) + " · " + r[0].Text
				}
				return ""
			}, Disabled: func() bool { return app.ComposerDraft.Get() != "" || len(app.PendingAttachments.Get()) > 0 }, OnPress: func() {
				app.Chat.RestoreQueued(core.Untracked(cx, func() string { return app.ActiveHostID.Get() + "/session:" + owner() }), 0)
			}}
		}},
		core.EachFunc(queued, func(m protocol.QueuedMessage) string { return app.ActiveHostID.Get() + owner() + m.ID }, workspace.EqualQueuedMessage, func(cx *core.Scope, msg func() protocol.QueuedMessage, index func() int) core.Node {
			session, m := core.Untracked(cx, owner), core.Untracked(cx, msg)
			busy := func() bool { return app.QueueMoving(session) || app.SelectedSessionMoved() || !phone.Online(app) }
			return pendingBubble(cx, "queue-row-"+m.ID, "queue-sheet", func() string { return messageText(msg().Text, attachmentNames(msg().Attachments)) }, func() string { return locales.PhThreadPending(cx) }, nil, func(cx *core.Scope) []phone.ActionRow {
				move := func(id string, icon phone.Icon, text func(*core.Scope) string, by int) phone.ActionRow {
					return phone.ActionRow{TestID: id, Icon: icon, Text: func() string { return text(cx) }, Disabled: busy, OnPress: func() {
						if all, i := core.Untracked(cx, queued), core.Untracked(cx, index)+by; i >= 0 && i < len(all) {
							app.MoveQueuedMessage(session, m.ID, all[i].ID)
						}
					}}
				}
				rows := []phone.ActionRow{
					{TestID: "queue-promote", Icon: lucide.Send, Text: func() string {
						if t.Running() {
							return locales.QueueStopAndSend(cx)
						}
						return locales.PhThreadSendNow(cx)
					}, Disabled: busy, OnPress: func() { app.SendQueuedMessageNow(session, m.ID) }},
					{TestID: "queue-edit", Icon: lucide.Pencil, Text: func() string { return locales.PhThreadEdit(cx) }, Disabled: busy, OnPress: func() {
						app.EditQueuedMessage(session, core.Untracked(cx, msg))
						app.Shell.FocusComposer.Set(true)
					}},
				}
				if index() > 0 {
					rows = append(rows, move("queue-up", lucide.ArrowUp, locales.QueueUp, -1))
				}
				if index() < len(queued())-1 {
					rows = append(rows, move("queue-down", lucide.ArrowDown, locales.QueueDown, 1))
				}
				return append(rows, phone.ActionRow{TestID: "queue-withdraw", Icon: lucide.X, Danger: true, Text: func() string { return locales.PhThreadWithdraw(cx) }, Disabled: busy, OnPress: func() { app.RemoveQueuedMessage(session, core.Untracked(cx, msg)) }})
			})
		}),
		core.EachFunc(app.Outbox.ForComposer, func(e state.OutboxEntry) string { return e.ID }, workspace.EqualOutboxEntry, func(cx *core.Scope, entry func() state.OutboxEntry, _ func() int) core.Node {
			id := core.Untracked(cx, entry).ID
			return pendingBubble(cx, "tray-outbox", "outbox-drawer", func() string { return entry().Summary() }, func() string { return locales.OutboxWaiting(cx) }, nil, func(cx *core.Scope) []phone.ActionRow {
				return []phone.ActionRow{{TestID: "outbox-cancel", Icon: lucide.Undo2, Text: func() string { return locales.PhThreadWithdraw(cx) }, OnPress: func() { app.Outbox.Cancel(id) }}}
			})
		}),
		t.scheduled(cx),
	}
}

// scheduled are the messages that wait for their time, the next one first. Each says when it goes, or why it did not.
func (t *phoneThread) scheduled(cx *core.Scope) core.Node {
	app, colors := t.App, t.colors
	return core.EachFunc(func() []protocol.LaterMessage {
		if a := t.Session(); a != nil {
			return a.LaterMessages
		}
		return nil
	}, func(m protocol.LaterMessage) string { return app.ActiveHostID.Get() + t.SessionID() + m.ID }, workspace.EqualLaterMessage, func(cx *core.Scope, msg func() protocol.LaterMessage, _ func() int) core.Node {
		session, id := core.Untracked(cx, t.SessionID), core.Untracked(cx, msg).ID
		offline := func() bool { return !phone.Online(app) }
		when := func() string {
			if m := msg(); m.Error == "" {
				return shellkit.WakeLabel(cx, m.SendAt, cx.WallTime())
			}
			return locales.LaterNotSent(cx, msg().Error)
		}
		tint := func() core.Color {
			if msg().Error != "" {
				return colors.Danger()
			}
			return colors.Muted()
		}
		return pendingBubble(cx, "later-row-"+id, "later-sheet", func() string { return messageText(msg().Text, attachmentNames(msg().Attachments)) }, when, phone.Label(when, phone.TypeMeta, tint, 2), func(cx *core.Scope) []phone.ActionRow {
			return []phone.ActionRow{
				{TestID: "later-send-now", Icon: lucide.Send, Text: func() string { return locales.PhThreadSendNow(cx) }, Disabled: offline, OnPress: func() { app.SendLaterNow(session, id) }},
				{TestID: "later-edit", Icon: lucide.Pencil, Text: func() string { return locales.PhThreadEdit(cx) }, Disabled: offline, OnPress: func() {
					app.EditLater(session, core.Untracked(cx, msg))
					app.Shell.FocusComposer.Set(true)
				}},
				{TestID: "later-withdraw", Icon: lucide.X, Danger: true, Text: func() string { return locales.PhThreadWithdraw(cx) }, Disabled: offline, OnPress: func() { app.WithdrawLater(session, core.Untracked(cx, msg)) }},
			}
		})
	})
}

func attachmentNames(all []protocol.SessionAttachment) []string {
	out := make([]string, len(all))
	for i, a := range all {
		out[i] = cmp.Or(a.Name, state.ContextAttachmentLabel(a))
	}
	return out
}

// messageText is a message with what it carries after it.
func messageText(text string, names []string) string {
	return strings.TrimSpace(strings.Join(append([]string{text}, names...), "\n"))
}

// pendingBubble is a message that is not sent yet: the user's bubble, faded, with a clock. A tap opens what can still be done about it. note, when not nil, stands under it.
func pendingBubble(cx *core.Scope, id, sheet string, text, why func() string, note core.Node, rows func(*core.Scope) []phone.ActionRow) core.Node {
	colors := phone.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	return core.View{Style: core.Style{AlignItems: core.AlignEnd, Padding: core.Edges{Left: 44}}, Children: []core.Node{
		base.Button{TestID: id, LabelFunc: func() string { return why() + ", " + text() }, OnPress: func(core.PressEvent) { open.Set(true) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, JustifyContent: core.JustifyEnd, Gap: 8, MinHeight: core.Pt(phone.Target), MaxWidth: core.Pct(100)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				core.View{Style: core.Style{Height: core.Pt(41), JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.Clock, 16, colors.Faint)}},
				core.View{Style: core.Style{Opacity: core.Alpha(.55), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pt(bubbleWidth)}, Children: []core.Node{phoneBubble(cx, text, func(*core.Scope) core.Node { return core.Group{} })}},
			}},
		note,
		phone.Sheet{TestID: sheet, Open: open.Get, OnClose: func() { open.Set(false) }, Title: why, Children: []core.Node{
			phone.Pad(0, core.View{Style: core.Style{Padding: core.Edges{Bottom: 8}}, Children: []core.Node{phone.Label(text, phone.TypeBody, colors.Muted, 3)}}),
			core.Dynamic(func(cx *core.Scope) core.Node {
				var out []core.Node
				for _, r := range rows(cx) {
					run := r.OnPress
					r.OnPress = func() { open.Set(false); run() }
					out = append(out, r)
				}
				return phone.Actions(cx, out...)
			}),
		}},
	}}
}

// asideCount is how many things go on beside the turn: a goal, work in the background, sub-agents and side chats (tracked).
func (t *phoneThread) asideCount() int {
	a := t.Session()
	if a == nil {
		return 0
	}
	n := len(a.BackgroundWork) + len(workspace.ChildSessions(t.App, a.ID)) + len(workspace.VisibleProviderSubagents(a)) + len(t.App.SideChatsOf(a.ID))
	if a.Goal != nil {
		n++
	}
	return n
}

// beside is the line that leads to what goes on beside the turn.
func (t *phoneThread) beside(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return t.asideCount() > 0 }, Then: func(cx *core.Scope) core.Node {
		return threadLine{TestID: "thread-beside", Icon: lucide.Workflow, Tint: t.colors.Muted, Text: func() string {
			// A single one says what it is.
			if a := t.Session(); a != nil && t.asideCount() == 1 {
				switch subs := workspace.VisibleProviderSubagents(a); {
				case a.Goal != nil:
					return a.Goal.Objective
				case len(a.BackgroundWork) > 0:
					return backgroundTitle(cx, a.BackgroundWork[0])
				case len(subs) > 0:
					label, _ := reviewdata.SubagentLabel(subs[0])
					return label
				}
				if all := append(workspace.ChildSessions(t.App, a.ID), t.App.SideChatsOf(a.ID)...); len(all) > 0 && strings.TrimSpace(all[0].Title) != "" {
					return all[0].Title
				}
			}
			return locales.PhThreadBeside(cx)
		}, Value: func() string { return strconv.Itoa(t.asideCount()) }, OnPress: func() { t.asides.Set(true) }}
	}}
}

func backgroundTitle(cx *core.Scope, it protocol.BackgroundWorkItem) string {
	return reviewdata.NonEmpty(it.Description, reviewui.OneLine(it.Command), workspace.BackgroundKindLabel(cx, it.Kind))
}

// asideRow is one thing beside the turn: what it is, how it stands and one thing to do about it.
type asideRow struct {
	TestID       string
	Icon         core.Node
	Text, Detail func() string
	OnPress      func()
	Action       core.Node
}

func (r asideRow) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	words := core.View{Style: phone.Grow.Merge(core.Style{Gap: 1}), Children: []core.Node{
		phone.Label(r.Text, phone.TypeLabel, colors.Text, 2),
		core.Show{When: func() bool { return r.Detail() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(r.Detail, phone.TypeMeta, colors.Faint, 3) }},
	}}
	icon := core.View{Style: core.Style{Width: core.Pt(20), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{r.Icon}}
	line := phone.Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14, MinHeight: core.Pt(56), Padding: core.Symmetric(8, 0)})
	body := core.Node(core.View{Style: line, Children: []core.Node{icon, words}})
	if r.OnPress != nil {
		body = base.Button{TestID: r.TestID, LabelFunc: func() string { return phone.Spoken(r.Text(), strings.ReplaceAll(r.Detail(), "\n", ", ")) }, OnPress: func(core.PressEvent) { r.OnPress() }, Style: line, StyleFunc: phone.Pressed(cx), Children: []core.Node{icon, words, theme.Icon(lucide.ChevronRight, 18, colors.Faint)}}
	}
	kids := []core.Node{body}
	if r.Action != nil {
		kids = append(kids, r.Action)
	}
	return core.View{Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Edges{Left: phone.Inset, Right: 8}}, Children: kids},
		phone.Hairline(cx, reviewui.StepEdge),
	}}
}

// besideSheet lists the goal, the work in the background, the sub-agents and the side chats of the session.
func (t *phoneThread) besideSheet(cx *core.Scope) core.Node {
	app, colors := t.App, t.colors
	session := func() protocol.SessionSnapshot {
		if a := t.Session(); a != nil {
			return *a
		}
		return protocol.SessionSnapshot{}
	}
	leave := func(run func()) func() { return func() { t.asides.Set(false); run() } }
	icon := func(i phone.Icon) core.Node { return theme.Icon(i, 20, colors.Text) }
	return phone.Sheet{TestID: "thread-beside-sheet", Open: func() bool { return t.asides.Get() && t.asideCount() > 0 && t.onTop() }, OnClose: func() { t.asides.Set(false) }, Title: func() string { return locales.PhThreadBeside(cx) }, Children: []core.Node{
		core.Show{When: func() bool { return session().Goal != nil }, Then: func(cx *core.Scope) core.Node {
			now := workspace.EverySecond(cx)
			goal := func() protocol.SessionGoal {
				if g := session().Goal; g != nil {
					return *g
				}
				return protocol.SessionGoal{}
			}
			return core.Group{
				asideRow{TestID: "goal-row", Icon: icon(lucide.Goal), Text: func() string { return goal().Objective }, Detail: func() string {
					text := workspace.GoalStatusLabel(cx, goal().Status) + " · " + workspace.GoalProgress(cx, goal(), now())
					if note := workspace.GoalNote(cx, goal()); note != "" {
						text += "\n" + note
					}
					return text
				}},
				phone.ActionRow{TestID: "goal-pause", Icon: lucide.CirclePause, Text: func() string {
					if goal().Status == protocol.GoalActive {
						return locales.GoalPause(cx)
					}
					return locales.GoalResume(cx)
				}, OnPress: func() {
					app.SetSessionGoalPaused(core.Untracked(cx, session).ID, core.Untracked(cx, goal).Status == protocol.GoalActive)
				}},
				phone.ActionRow{TestID: "goal-clear", Icon: lucide.X, Danger: true, Text: func() string { return locales.GoalClear(cx) }, OnPress: func() { app.ClearSessionGoal(core.Untracked(cx, session).ID) }},
				phone.Hairline(cx, reviewui.StepEdge),
			}
		}},
		core.EachFunc(func() []protocol.BackgroundWorkItem { return session().BackgroundWork }, func(it protocol.BackgroundWorkItem) string { return it.ID + it.StopToken }, workspace.EqualBackgroundWorkItem, func(cx *core.Scope, it func() protocol.BackgroundWorkItem, _ func() int) core.Node {
			now, stopping := workspace.EverySecond(cx), core.NewSignal(cx, false)
			first := core.Untracked(cx, it)
			row := asideRow{Icon: icon(workspace.BackgroundKindIcon(first.Kind)), Text: func() string { return backgroundTitle(cx, it()) }, Detail: func() string {
				return workspace.BackgroundKindLabel(cx, it().Kind) + " · " + phoneSpan(cx, now().Sub(it().StartedAt))
			}}
			if first.CanStop {
				row.Action = phone.DangerAction(cx, "background-work-stop-"+first.ID, func() string {
					if stopping.Get() {
						return locales.BackgroundWorkStopping(cx)
					}
					return locales.BackgroundWorkStop(cx)
				}, stopping.Get, func() {
					stopping.Set(true)
					app.StopBackgroundWork(core.Untracked(cx, session).ID, core.Untracked(cx, it), func() { stopping.Set(false) })
				})
			}
			return row
		}),
		core.EachFunc(func() []protocol.SessionSnapshot { return workspace.ChildSessions(app, t.SessionID()) }, func(a protocol.SessionSnapshot) string { return a.ID }, workspace.EqualSessionSnapshot, func(cx *core.Scope, a func() protocol.SessionSnapshot, _ func() int) core.Node {
			first := core.Untracked(cx, a)
			row := asideRow{TestID: "subagent-open-" + first.ID, Icon: theme.ProviderMark{Provider: first.Provider, Extends: app.ProviderExtends(first.Provider), Size: 20}, Text: func() string { return reviewdata.NonEmpty(a().Title, a().Provider) }, Detail: func() string { return workspace.ChildStatusLabel(cx, a()) },
				OnPress: leave(func() { app.OpenTaskEntry(state.TaskEntry{SessionID: first.ID}) })}
			row.Action = core.Show{When: func() bool { return workspace.ChildIsFinished(a()) }, Then: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "subagent-archive-" + first.ID, Icon: lucide.Archive, Tint: colors.Muted, Label: func() string { return locales.SubagentArchive(cx) }, OnPress: func() { app.ArchiveSession(first.ID) }}
			}}
			return row
		}),
		core.EachFunc(func() []protocol.ProviderSubagent { a := session(); return workspace.VisibleProviderSubagents(&a) }, func(s protocol.ProviderSubagent) string { return s.ID }, workspace.EqualProviderSubagent, func(cx *core.Scope, s func() protocol.ProviderSubagent, _ func() int) core.Node {
			first := core.Untracked(cx, s)
			return asideRow{TestID: "provider-subagent-open-" + first.ID, Icon: icon(lucide.Workflow), Text: func() string { l, _ := reviewdata.SubagentLabel(s()); return l }, Detail: func() string {
				text := reviewdata.SubagentStatusLabel(cx, s().Status)
				if _, kind := reviewdata.SubagentLabel(s()); kind != "" {
					text += " · " + kind
				}
				return text
			}, OnPress: leave(func() { app.OpenSubagentTranscript(first.ParentSessionID, first.ID) }), Action: core.Show{When: func() bool { return s().Status.Finished() }, Then: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "provider-subagent-dismiss-" + first.ID, Icon: lucide.X, Tint: colors.Muted, Label: func() string { return locales.SubagentDismiss(cx) }, OnPress: func() { app.DismissProviderSubagent(first.ParentSessionID, first.ID) }}
			}}}
		}),
		core.EachFunc(func() []protocol.SessionSnapshot { return app.SideChatsOf(t.SessionID()) }, func(a protocol.SessionSnapshot) string { return a.ID }, workspace.EqualSessionSnapshot, func(cx *core.Scope, a func() protocol.SessionSnapshot, _ func() int) core.Node {
			id := core.Untracked(cx, a).ID
			return asideRow{TestID: "side-chat-open-" + id, Icon: icon(lucide.MessagesSquare), Text: func() string { return reviewdata.NonEmpty(a().Title, locales.SideChatTitle(cx)) }, Detail: func() string { return workspace.ChildStatusLabel(cx, a()) }, OnPress: leave(func() { app.OpenSideChat(id) })}
		}),
		core.Show{When: func() bool {
			n := 0
			for _, a := range workspace.ChildSessions(app, t.SessionID()) {
				if workspace.ChildIsFinished(a) {
					n++
				}
			}
			return n > 1
		}, Then: func(cx *core.Scope) core.Node {
			return phone.ActionRow{TestID: "subagents-archive-finished", Icon: lucide.Archive, Text: func() string { return locales.SubagentsArchiveFinished(cx) }, OnPress: func() { app.ArchiveFinishedSubagents(core.Untracked(cx, t.SessionID)) }}
		}},
	}}
}
