package screens

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// staffPage is one employee: who they are, what they work on, what they ask in full, what can be done with them, and the field that writes to them.
func (c *controlPhone) staffPage(cx *core.Scope) core.Node {
	colors := c.colors
	id := c.app.Shell.StaffID.Get
	var kept controlEmployee
	emp := core.NewMemoFunc(cx, func() controlEmployee {
		// A page on its way out draws the employee it had.
		if e, ok := c.byID()[id()]; ok {
			kept = e
		}
		return kept
	}, func(a, b controlEmployee) bool { return reflect.DeepEqual(a, b) }).Get
	need := core.NewMemoFunc(cx, func() controlNeed { return controlNeedOf(emp()) }, func(a, b controlNeed) bool { return reflect.DeepEqual(a, b) }).Get
	known := core.NewMemo(cx, func() bool { return emp().ID != "" }).Get
	moving, answered := core.NewSignal(cx, false), core.NewSignal(cx, "")
	cx.Effect(func() {
		if _, ok := c.held.Get()[id()]; ok {
			answered.Set(id())
		}
	})
	// next is who waits after this employee.
	next := core.NewMemoFunc(cx, func() controlEmployee {
		held := c.held.Get()
		for _, r := range arrangeControlRows(nil, c.now(), false) {
			if r.Section != sectionNeeds {
				break
			}
			if _, ok := held[r.ID]; !ok && r.ID != id() {
				return c.byID()[r.ID]
			}
		}
		return controlEmployee{}
	}, func(a, b controlEmployee) bool { return a.ID == b.ID && a.Name == b.Name }).Get
	waits := func() bool { return next().ID != "" }
	goNext := func() { c.openStaff(next()) }
	text := func(of func() string, style core.Style, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return of() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{phone.Label(of, style, tint, 0)}}
		}}
	}
	return core.View{TestID: "studio-ctrl-staff", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return "" }, func() { c.app.Shell.MobileBack() }, core.Show{When: waits, Then: func(cx *core.Scope) core.Node {
			return base.Button{TestID: "studio-ctrl-next", LabelFunc: func() string { return locales.PhoneNextPerson(cx, next().Name) }, OnPress: func(core.PressEvent) { goNext() },
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: 12, Right: 8}}, Children: []core.Node{
					phone.Label(func() string { return locales.PhoneNext(cx) }, phone.TypeButton.Merge(core.Style{FontWeight: ui.Medium}), colors.Muted, 1), ui.Icon(lucide.ChevronRight, 18, colors.Muted),
				}}
		}}),
		core.Show{When: known, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Column("studio-ctrl-staff-body",
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14, Padding: core.Edges{Top: 2, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
						phone.Avatar{Size: 52, Name: func() string { return emp().Name }, Badge: func() phone.Badge { return c.badge(emp()) }},
						core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 1}, Children: []core.Node{
							core.Text{Role: core.RoleHeader, ContentFunc: func() string { return emp().Name }, MaxLines: 2, Style: phone.TypePerson, StyleFunc: ui.Colored(colors.Text)},
							phone.Label(func() string {
								e := emp()
								return strings.Join(slices.DeleteFunc([]string{e.Role, c.department(e)}, func(s string) bool { return s == "" }), " · ")
							}, phone.TypeBody, colors.Muted, 2),
						}},
					}},
					text(func() string {
						// An agent named after its task has said it already.
						if e := emp(); e.TaskLabel != e.Name {
							return e.TaskLabel
						}
						return ""
					}, phone.TypeTask, colors.Text),
					text(func() string {
						if e := emp(); controlSectionOf(e) == sectionFailed || need().Kind == needLook {
							if why := controlWaitText(cx, e.WaitReason); why != e.TaskLabel {
								return why
							}
						}
						return ""
					}, phone.TypeBody, func() core.Color {
						if need().Kind == needLook {
							return colors.Waiting()
						}
						return colors.Danger()
					}),
					core.Dynamic(func(cx *core.Scope) core.Node {
						n := need()
						if n.Kind == needNothing || n.Kind == needLook {
							return core.Group{}
						}
						return core.View{TestID: "studio-ctrl-request", Style: core.Style{Gap: 10, Padding: core.Edges{Top: 20, Left: phone.Inset, Right: phone.Inset}}, Children: c.pageRequest(cx, emp, n)}
					}),
					core.Show{When: func() bool { return answered.Get() == id() && need().Kind == needNothing && waits() }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Padding: core.Edges{Top: 20, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
							phone.Button{TestID: "studio-ctrl-next-person", Text: func() string { return locales.PhoneNextPerson(cx, next().Name) }, OnPress: goNext},
						}}
					}},
					core.View{Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Top: 18}}, StyleFunc: ui.Filled(colors.Line)},
					c.staffActions(cx, emp, moving),
				),
				c.staffDock(cx, emp),
				c.moveSheet(cx, emp, moving),
			}
		}},
	}}
}

// staffActions are the rows that apply to the employee, Stop always last.
func (c *controlPhone) staffActions(cx *core.Scope, emp func() controlEmployee, moving *core.Signal[bool]) core.Node {
	off := func() bool { return !c.online() || c.deps.game.Busy.Get() }
	when := func(shown func(controlEmployee) bool, row phone.ActionRow) core.Node {
		// Each row carries its own hairline, so the list stays whole as rows come and go.
		return core.Show{When: func() bool { return shown(emp()) }, Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{row, core.View{Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: 51}}, StyleFunc: ui.Filled(c.colors.Line)}}}
		}}
	}
	label := func(text func(*core.Scope) string) func() string { return func() string { return text(cx) } }
	return core.View{Children: []core.Node{
		when(func(e controlEmployee) bool { return e.AgentID != "" }, phone.ActionRow{TestID: "studio-ctrl-open-chat", Icon: lucide.MessageCircle, Text: label(locales.StudioControlOpenChat), Push: true, OnPress: func() { c.app.OpenAgent(emp().AgentID) }}),
		when(func(e controlEmployee) bool { return e.HasMission }, phone.ActionRow{TestID: "studio-ctrl-open-order", Icon: lucide.ClipboardList, Text: label(locales.PhoneOrder), Push: true, Value: func() string {
			if it := c.deps.find(emp().MissionID); it.ID != "" {
				return studioPhase(cx, it)
			}
			return ""
		}, OnPress: func() { c.openOrder(emp().MissionID) }}),
		when(func(e controlEmployee) bool { return e.HasMission && e.MissionCheck != "" }, phone.ActionRow{TestID: "studio-ctrl-recheck", Icon: lucide.RefreshCw, Text: label(locales.StudioControlRecheck), Value: func() string { return emp().MissionCheck }, ValueMono: true, Disabled: off, OnPress: func() { c.control(emp(), "recheck") }}),
		when(func(e controlEmployee) bool { return e.StaffRecord != nil }, phone.ActionRow{TestID: "studio-ctrl-move", Icon: lucide.ArrowLeftRight, Text: label(locales.StudioControlReassign), Value: func() string { return c.department(emp()) }, Push: true, Disabled: off, OnPress: func() {
			e := emp()
			c.moveLevel.Set(e.Level)
			c.moveRoom.Set(e.Room)
			moving.Set(true)
		}}),
		when(func(e controlEmployee) bool { return controlNeedOf(e).Kind == needNothing && e.resumable() }, phone.ActionRow{TestID: "studio-ctrl-resume", Icon: lucide.Play, Text: label(locales.BotsResume), Disabled: off, OnPress: func() { c.control(emp(), "resume") }}),
		when(func(e controlEmployee) bool { return controlSectionOf(e) == sectionWorking }, phone.ActionRow{TestID: "studio-ctrl-stop", Icon: lucide.Square, Text: label(locales.AgentStop), Danger: true, Disabled: func() bool { return !c.online() }, OnPress: func() { c.stop(emp()) }}),
	}}
}

// staffDock writes to the employee: it steers one at work, messages an idle agent, adds a note to an order, or gives a new one (planControlCommand).
func (c *controlPhone) staffDock(cx *core.Scope, emp func() controlEmployee) core.Node {
	off := func() bool { return !c.online() }
	send := func() { c.sendInlineCommand(emp()) }
	return phone.Dock(cx,
		phone.Field{TestID: "studio-ctrl-cmd-input", Value: c.commandText.Get, OnChange: c.commandText.Set, OnSubmit: send, Multiline: true, Disabled: off, Placeholder: func() string { return locales.PhoneMessage(cx, shortName(emp().Name)) }},
		phone.SendButton(cx, "studio-ctrl-cmd-send", func() string { return locales.AgentSend(cx) }, func() bool { return off() || strings.TrimSpace(c.commandText.Get()) == "" }, send),
	)
}

// shortName is name cut to what a one-line placeholder has room for, as an agent is named after its task.
func shortName(name string) string {
	const most = 16
	if r := []rune(name); len(r) > most {
		return strings.TrimSpace(string(r[:most])) + "…"
	}
	return name
}

// pageRequest asks n in full: the whole command, every question, and the answers a row has no room for.
func (c *controlPhone) pageRequest(cx *core.Scope, emp func() controlEmployee, n controlNeed) []core.Node {
	colors := c.colors
	id := emp().ID
	off := func() bool { return !c.online() }
	title := func(text, aside string) core.Node {
		kids := []core.Node{phone.Label(func() string { return text }, phone.TypeName.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 0)}
		if aside != "" && aside != text {
			kids = append(kids, phone.Label(func() string { return aside }, phone.TypeMeta, colors.Faint, 1))
		}
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: kids}
	}
	box := func(text core.Node) core.Node {
		return core.Scroll{TestID: "studio-ctrl-request-text", Style: core.Style{MaxHeight: core.Pt(274), CornerRadius: 8, BorderWidth: 1}, StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		}, Children: []core.Node{core.View{Style: core.Style{Padding: core.Symmetric(11, 14)}, Children: []core.Node{text}}}}
	}
	button := func(name string, kind phone.Kind, text func(*core.Scope) string, press func()) core.Node {
		return phone.Button{TestID: "studio-ctrl-" + name, Kind: kind, Grow: true, Text: func() string { return text(cx) }, Disabled: off, OnPress: press}
	}
	answer := func(send func()) { c.answer(emp(), locales.PhoneAnswered(cx), send) }

	switch n.Kind {
	case needPermission:
		p := n.Permission
		kids := []core.Node{title(n.Title(), p.ToolName)}
		if text, mono := n.Text(); text != "" {
			style := phone.TypeBody
			if mono {
				style = phone.TypeMono.Merge(core.Style{FontSize: 14, LineHeight: 21})
			}
			kids = append(kids, box(core.Text{Content: text, Selectable: core.SelectableOn, Style: style, StyleFunc: ui.Colored(colors.Text)}))
			if p.Description != "" && p.Description != text && p.Description != n.Title() {
				kids = append(kids, phone.Label(func() string { return p.Description }, phone.TypeBody, colors.Muted, 0))
			}
		}
		sure := core.NewSignal(cx, false)
		return append(kids, c.answered(cx, id, core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
				c.sized(button("perm-deny", phone.Secondary, locales.PermissionDeny, func() { c.allow(cx, emp(), n, protocol.PermissionDeny) })),
				c.sized(button("perm-allow", phone.Primary, locales.PermissionAllowOnce, func() { c.allow(cx, emp(), n, protocol.PermissionAllowOnce) })),
			}},
			phone.Button{TestID: "studio-ctrl-perm-always", Kind: phone.Plain, Text: func() string { return locales.PermissionAllowAlways(cx) }, Disabled: off, OnPress: func() { sure.Set(true) }},
			ui.AlertDialog{TestID: "studio-ctrl-always-confirm", Open: sure.Get, OnOpenChange: func(v bool, _ base.Reason) { sure.Set(v) }, Title: nonEmptyStr(p.ToolName, n.Title()), Actions: []ui.AlertAction{
				{TestID: "studio-ctrl-always-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
				{TestID: "studio-ctrl-always-yes", Variant: ui.ButtonPrimary, TextFunc: func() string { return locales.PermissionAllowAlways(cx) }, OnPress: func() { c.allow(cx, emp(), n, protocol.PermissionAllowAlways) }},
			}},
		}}))
	case needPlan:
		kids := []core.Node{title(nonEmptyStr(n.Question.Title, locales.StudioApprovals(cx)), "")}
		if n.Question.PlanText != "" {
			kids = append(kids, box(ui.TextView{Markdown: n.Question.PlanText, Selectable: true}))
		}
		notes := c.replyText
		return append(kids, c.answered(cx, id, core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
			// What is written goes back with the plan, or along with its approval.
			phone.Field{TestID: "studio-ctrl-reply-input", Value: notes.Get, OnChange: notes.Set, Multiline: true, Disabled: off, Placeholder: func() string { return locales.StudioControlReplyPlaceholder(cx) }},
			core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
				c.sized(phone.Button{TestID: "studio-ctrl-plan-revise", Text: func() string { return locales.HomeReply(cx) }, Disabled: func() bool { return off() || strings.TrimSpace(notes.Get()) == "" }, OnPress: func() {
					answer(func() {
						c.app.SetQuestionNotes(n.Question, notes.GetUntracked())
						c.app.DeclineQuestion(n.Question)
						notes.Set("")
					})
				}}),
				c.sized(button("plan-approve", phone.Primary, locales.StudioControlApprovePlan, func() {
					answer(func() {
						c.app.SetQuestionNotes(n.Question, notes.GetUntracked())
						c.app.SubmitQuestion(n.Question)
						notes.Set("")
					})
				})),
			}},
		}}))
	case needAccept:
		it := c.deps.find(n.ID)
		return []core.Node{title(nonEmptyStr(it.Title, emp().TaskLabel), studioPhase(cx, it)), c.answered(cx, id, core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
			c.sized(phone.Button{TestID: "studio-ctrl-request-open", Text: func() string { return locales.ShellOpen(cx) }, OnPress: func() { c.openOrder(n.ID) }}),
			c.sized(button("accept", phone.Primary, locales.PhoneAccept, func() { c.accept(cx, emp()) })),
		}})}
	}

	// A question. One choice of a single question answers at once; a form or a free answer has a send button.
	q := n.Question
	at := len(n.Choices()) > 0
	var kids, form []core.Node
	free := len(q.Questions) == 0
	for i, item := range q.Questions {
		free = free || len(item.Options) == 0
		ask := title(nonEmptyStr(item.Question, item.Header), "")
		if i > 0 {
			ask = core.View{Style: core.Style{Margin: core.Edges{Top: 8}}, Children: []core.Node{ask}}
		}
		if len(q.Questions) == 1 {
			// The question stays readable while its answer shows.
			kids = append(kids, ask)
		} else {
			form = append(form, ask)
		}
		var opts []core.Node
		key := state.QuestionAnswerKey(item)
		for j, o := range item.Options {
			on := func() bool {
				return !at && slices.Contains(strings.Split(c.app.QuestionAnswerOf(q).Picked[key], ", "), o.Label)
			}
			opts = append(opts, phone.ActionRow{TestID: fmt.Sprintf("studio-ctrl-qopt-%d-%d", i, j), Text: func() string { return o.Label }, Checked: on, Disabled: off, OnPress: func() {
				if at {
					answer(func() { c.app.PickQuestionOption(q, i, o.Label); c.app.SubmitQuestion(q) })
					return
				}
				c.app.PickQuestionOption(q, i, o.Label)
			}})
			if o.Description != "" {
				opts[len(opts)-1] = core.View{Children: []core.Node{opts[len(opts)-1], core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 10}, Margin: core.Edges{Top: -6}}, Children: []core.Node{phone.Label(func() string { return o.Description }, phone.TypeMeta, colors.Faint, 3)}}}}
			}
		}
		if len(opts) > 0 {
			var lined []core.Node
			for _, o := range opts {
				lined = append(lined, o, phone.Hairline(cx, phone.Inset))
			}
			form = append(form, core.View{Style: core.Style{CornerRadius: 8, BorderWidth: 1, Overflow: core.Hidden}, StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
			}, Children: lined})
		}
	}
	if len(kids) == 0 && q.Title != "" {
		kids = append(kids, title(q.Title, ""))
	}
	reply := c.replyText
	send := func() {
		text := strings.TrimSpace(reply.GetUntracked())
		if free && text == "" {
			return
		}
		answer(func() {
			reply.Set("")
			if len(q.Questions) == 1 && free {
				// A free answer goes under its question's own key, which every provider reads.
				c.app.AnswerQuestion(protocol.QuestionAnswerRequest{AgentID: q.AgentID, QuestionID: q.ID, Approved: true, Answers: map[string]string{state.QuestionAnswerKey(q.Questions[0]): text}, Feedback: text})
				return
			}
			c.app.SetQuestionNotes(q, text)
			c.app.SubmitQuestion(q)
		})
	}
	if free || !at {
		form = append(form, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 8}, Children: []core.Node{
			phone.Field{TestID: "studio-ctrl-reply-input", Value: reply.Get, OnChange: reply.Set, OnSubmit: send, Multiline: true, Disabled: off, Placeholder: func() string { return locales.StudioControlReplyPlaceholder(cx) }},
			phone.SendButton(cx, "studio-ctrl-reply-send", func() string { return locales.StudioControlReply(cx) }, func() bool { return off() || free && strings.TrimSpace(reply.Get()) == "" }, send),
		}})
	}
	return append(kids, c.answered(cx, id, core.View{Style: core.Style{Gap: 10}, Children: form}))
}

// moveSheet gives a permanent employee another department or floor.
func (c *controlPhone) moveSheet(cx *core.Scope, emp func() controlEmployee, open *core.Signal[bool]) core.Node {
	d := c.deps
	changed := func() bool { e := emp(); return c.moveRoom.Get() != e.Room || c.moveLevel.Get() != e.Level }
	level := func() int { return max(0, min(c.moveLevel.Get(), d.floors()-1)) }
	return phone.Sheet{TestID: "studio-ctrl-move-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.PhoneMoveTitle(cx, emp().Name) }, Children: []core.Node{
		core.Show{When: func() bool { return d.floors() > 1 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(6, phone.Inset)}, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				levels := make([]int, d.floors())
				for i := range levels {
					levels[i] = i
				}
				floor := func(l int) string { return fmt.Sprintf("%dF", l+1) }
				return phone.Segments(cx, "studio-ctrl-move-floor-", levels, floor, func(l int) string { return fmt.Sprint(l + 1) }, level, c.moveLevel.Set)
			})}}
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			l := level()
			return phone.Actions(cx, c.departments(cx, "studio-ctrl-move-room-", l, func(id string) bool { return c.moveRoom.Get() == id }, func(id string) { c.moveRoom.Set(id) })...)
		}),
		core.View{Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
			phone.Button{TestID: "studio-ctrl-move-apply", Kind: phone.Primary, Text: func() string { return locales.PhoneMoveTo(cx, c.place(c.moveRoom.Get(), level())) }, Busy: d.game.Busy.Get, Disabled: func() bool { return !changed() || !c.online() }, OnPress: func() {
				updated, _, ok := reassignEmployeePayload(emp(), level(), c.moveRoom.GetUntracked(), newBeamID())
				if !ok {
					return
				}
				d.game.Employ(updated, func(protocol.StudioEmployee) {
					open.Set(false)
					d.app.NotifyInfo(locales.StudioControlMoved(cx))
				})
			}},
		}},
	}}
}

// departments lists the rooms of floor level that take orders, with who works there.
func (c *controlPhone) departments(cx *core.Scope, prefix string, level int, current func(string) bool, pick func(string)) []core.Node {
	var out []core.Node
	for _, r := range rooms {
		if !r.assignable() {
			continue
		}
		out = append(out, phone.ActionRow{TestID: prefix + r.id, Icon: studio.StationIcon(c.deps.kind(), r.id, level), Text: func() string { return c.deps.roomName(r.id, level) }, Value: func() string {
			var names []string
			for _, p := range c.deps.game.Staff.Get() {
				if p.Room == r.id && p.Level == level {
					names = append(names, p.Name)
				}
			}
			return strings.Join(names, ", ")
		}, Checked: func() bool { return current(r.id) }, OnPress: func() { pick(r.id) }})
	}
	return out
}

// controlTarget is who a new order goes to: a department on a floor, everyone, or, when empty, the least busy department.
type controlTarget struct {
	Everyone bool
	Room     string
	Level    int
}
