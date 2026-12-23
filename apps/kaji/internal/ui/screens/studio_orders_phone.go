package screens

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// missionLook draws the parts a mission's detail is made of, so that the office's desk and the phone's page share what they say and do.
type missionLook struct {
	// small opens or changes something here, act sends something to the host, and danger ends something there.
	small, act, danger func(id string, icon func() *core.SVG, title func() string, press func()) core.Node
	line               func(...core.Node) core.Node
	block              func(id string, children []core.Node) core.Node
	say                func(text func() string, size core.Points, weight core.FontWeight, tint func() core.Color) core.Node
	prose              func(core.Text) core.Node
	field              func(motion.Input) core.Node
	// run is the one press that moves the work on, and quote sets a proposal apart.
	run   func(motion.Action) core.Node
	quote func(...core.Node) core.Node
	// rows lays out what may hold a bare small, act or danger, which on a phone is a row across the page.
	rows      func(...core.Node) []core.Node
	bad, good func() core.Color
}

// officeLook is the desk's: compact controls side by side on the office's panel.
func officeLook(row core.Style, inset func() core.Color, small func(string, func() *core.SVG, func() string, func()) core.Node) missionLook {
	return missionLook{
		small: small, act: small, danger: small,
		line: func(children ...core.Node) core.Node { return core.View{Style: row, Children: children} },
		block: func(id string, children []core.Node) core.Node {
			return core.View{TestID: id, Style: core.Style{Gap: 5, Padding: core.All(10), CornerRadius: 10}, StyleFunc: theme.Filled(inset), Children: children}
		},
		say: func(text func() string, size core.Points, weight core.FontWeight, tint func() core.Color) core.Node {
			return theme.Textf(text, size, weight, tint)
		},
		prose: func(t core.Text) core.Node { return t },
		field: func(in motion.Input) core.Node { return in },
		run:   func(a motion.Action) core.Node { return a },
		quote: func(children ...core.Node) core.Node {
			return core.View{Style: core.Style{Gap: 8, Padding: core.All(12), CornerRadius: 10}, StyleFunc: theme.Filled(inset), Children: children}
		},
		rows: func(nodes ...core.Node) []core.Node { return nodes },
		bad:  func() core.Color { return core.RGB(0xff918a) },
		good: func() core.Color { return core.RGB(0x70dbb7) },
	}
}

// phoneLook is a phone page's: rows a finger can press under one another, and the page's own type and colors. The office's sizes say how loud a text is there, which picks the phone's type.
func phoneLook(cx *core.Scope, app *state.AppState, game *state.StudioState) missionLook {
	colors := phone.ColorsOf(cx)
	unsent := func() bool { return !phone.Online(app) || game.Busy.Get() }
	action := func(danger bool, off func() bool) func(string, func() *core.SVG, func() string, func()) core.Node {
		return func(id string, icon func() *core.SVG, title func() string, press func()) core.Node {
			return phone.OrderAction{TestID: id, Icon: icon, Text: title, Danger: danger, Disabled: off, OnPress: press}
		}
	}
	// Only a status keeps its color.
	toned := func(tint, plain func() core.Color) func() core.Color {
		return func() core.Color {
			if c := tint(); c == colors.Danger() || c == colors.Up() {
				return c
			}
			return plain()
		}
	}
	return missionLook{
		small: action(false, nil), act: action(false, unsent), danger: action(true, unsent),
		line: func(children ...core.Node) core.Node { return phone.OrderBleed(phone.Actions(cx, children...)) },
		block: func(id string, children []core.Node) core.Node {
			return core.View{TestID: id, Style: core.Style{Gap: 6}, Children: append(children, phone.OrderBleed(phone.OrderRule(cx)))}
		},
		say: func(text func() string, size core.Points, weight core.FontWeight, tint func() core.Color) core.Node {
			switch {
			case size >= 15:
				return phone.Label(text, phone.TypeName, colors.Text, 0)
			case size <= 12:
				return phone.Label(text, phone.TypeMeta, toned(tint, colors.Muted), 0)
			case weight == ui.Regular:
				return phone.Label(text, phone.TypeBody, toned(tint, colors.Muted), 0)
			}
			return phone.Label(text, phone.TypeBody, toned(tint, colors.Text), 0)
		},
		prose: func(t core.Text) core.Node {
			switch {
			case t.Style.FontFamily != "":
				t.Style, t.StyleFunc = phone.TypeMono, theme.Colored(colors.Text)
			case t.Style.FontSize >= 16:
				t.Style, t.StyleFunc = phone.TypeName, theme.Colored(colors.Text)
			default:
				t.Style, t.StyleFunc = phone.TypeBody, theme.Colored(colors.Text)
			}
			return t
		},
		field: func(in motion.Input) core.Node {
			f := phone.OrderField{TestID: in.TestID, Label: in.LabelFunc, Value: in.Value, OnChange: in.OnChange}
			if in.PlaceholderFunc != nil {
				f.Hint = func() string {
					if hint := in.PlaceholderFunc(); hint != in.LabelFunc() {
						return hint
					}
					return ""
				}
			}
			return f
		},
		run: func(a motion.Action) core.Node {
			return phone.Button{TestID: a.TestID, Kind: phone.Primary, Text: a.TextFunc, Busy: a.Busy, Disabled: func() bool { return !phone.Online(app) || a.Disabled() }, OnPress: a.OnPress}
		},
		quote: func(children ...core.Node) core.Node { return core.View{Style: core.Style{Gap: 6}, Children: children} },
		rows:  func(nodes ...core.Node) []core.Node { return phoneRows(cx, nodes) },
		bad:   colors.Danger, good: colors.Up,
	}
}

// phoneRows takes the actions among a page's nodes to its edges, the ones that follow each other as one list.
func phoneRows(cx *core.Scope, nodes []core.Node) (out []core.Node) {
	var run []core.Node
	flush := func() {
		if len(run) > 0 {
			out, run = append(out, phone.OrderBleed(phone.Actions(cx, run...))), nil
		}
	}
	for _, n := range nodes {
		if _, ok := n.(phone.OrderAction); ok {
			run = append(run, n)
			continue
		}
		flush()
		out = append(out, n)
	}
	flush()
	return out
}

func phoneQueueIcon(action string) func() *core.SVG {
	switch action {
	case "hold":
		return lucide.Pause
	case "unhold":
		return lucide.Play
	case "expedite":
		return lucide.ArrowUp
	}
	return lucide.ArrowDown
}

// acceptable reports whether a mission in review passed what it had to: its quality review and its own command.
func acceptable(it protocol.BotItem) bool {
	e := it.Studio.Evidence
	return it.Studio.QualityApproved() && (e == nil || e.Failure == "" && (it.Studio.Check == "" || e.Passed()))
}

func inReview(it protocol.BotItem) bool {
	return it.Studio.Phase == "review" && it.Status == protocol.BotItemNeedsYou
}

// settles reports whether accepting a mission closes its round without starting the one its strategy proposes.
func settles(it protocol.BotItem) bool {
	return it.Studio.Strategy != nil && it.Studio.Strategy.Action == "propose" && !it.Studio.OwnerReview
}

// orderGroup is the section of the phone's orders a mission is listed in.
type orderGroup int

const (
	ordersNeedYou orderGroup = iota
	ordersWorking
	ordersStopped
	ordersQueued
	ordersAccepted
	ordersClosed // called off, sent back for another try, or followed by one
	orderGroups
)

// groupOrders sorts missions into the sections. The order of a section follows when work was ordered, or accepted, and not its progress, so that a row does not move under a finger.
func groupOrders(items []protocol.BotItem) (out [orderGroups][]protocol.BotItem) {
	replaced := map[string]bool{}
	for _, it := range items {
		if it.Studio.Previous != "" && it.Studio.QueuedAt == nil {
			replaced[it.Studio.Previous] = true
		}
	}
	for _, it := range items {
		phase, group := it.Studio.Phase, ordersQueued
		switch {
		case it.Status == protocol.BotItemClosed && phase == "review":
			group = ordersAccepted
		case it.Status == protocol.BotItemClosed, phase == "cancelled", phase == "returned", phase == "stopped" && replaced[it.ID]:
			group = ordersClosed
		case phase == "stopped", phase == "queue-error":
			group = ordersStopped
		case it.Status == protocol.BotItemNeedsYou:
			group = ordersNeedYou
		case it.Status == protocol.BotItemInProgress:
			group = ordersWorking
		}
		out[group] = append(out[group], it)
	}
	slices.Reverse(out[ordersNeedYou])
	slices.Reverse(out[ordersQueued])
	for _, g := range []orderGroup{ordersAccepted, ordersClosed} {
		slices.SortStableFunc(out[g], func(a, b protocol.BotItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	}
	return out
}

func orderBadge(app *state.AppState, it protocol.BotItem) phone.Badge {
	if it.Studio == nil {
		return phone.NoBadge
	}
	switch phase := it.Studio.Phase; {
	case it.Status == protocol.BotItemClosed && phase == "review":
		return phone.Done
	case it.Status == protocol.BotItemClosed, phase == "cancelled", phase == "returned":
		return phone.NoBadge
	case phase == "stopped", phase == "queue-error":
		return phone.Failed
	case it.Status == protocol.BotItemNeedsYou:
		if asks(app, it) {
			return phone.Question
		}
		return phone.Approve
	case it.Status == protocol.BotItemInProgress:
		return phone.Working
	}
	return phone.NoBadge
}

// asks reports whether a mission waits for an answer to its agent's question rather than for a yes or no.
func asks(app *state.AppState, it protocol.BotItem) bool {
	return it.Studio.Phase != "review" && slices.ContainsFunc(app.Agents.Get(), func(a protocol.AgentSnapshot) bool {
		return a.ID == it.Studio.ActiveID && len(a.PendingPermissions) == 0 && len(a.PendingQuestions) > 0
	})
}

func orderPhase(cx *core.Scope, app *state.AppState, it protocol.BotItem) string {
	switch {
	case it.Studio == nil:
		return ""
	case inReview(it):
		return locales.AttentionReady(cx)
	case it.Status == protocol.BotItemNeedsYou && it.Studio.Phase != "stopped" && it.Studio.Phase != "queue-error":
		if asks(app, it) {
			return locales.SidebarStatusQuestion(cx)
		}
		return locales.SidebarStatusApproval(cx)
	}
	return studioPhase(cx, it)
}

// ordersPage is what the phone's orders read and do. Its pages lie over one another: the order form, a mission, the operations and the list.
type ordersPage struct {
	app          *state.AppState
	game         *state.StudioState
	items        func() []protocol.BotItem
	find         func(string) protocol.BotItem
	current      func() protocol.BotItem
	show, reveal func(protocol.BotItem)
	department   func(protocol.BotItem) string
	projectLabel func(string) string
	section      *core.Signal[string]
	revising     *core.Signal[string]
	ordering     *core.Signal[bool]
	newOrder     func()
	complete     func() bool
	desk         core.Node
	form         orderForm
	operations   func(cx *core.Scope, shown func() bool, back func()) core.Node
}

func (p ordersPage) place(it protocol.BotItem) string {
	return p.projectLabel(it.Studio.ProjectID) + " · " + p.department(it)
}

func (p ordersPage) detail(it protocol.BotItem) string {
	if (it.Studio.Phase == "stopped" || it.Studio.Phase == "queue-error") && it.WaitReason != "" {
		return it.WaitReason
	}
	return p.place(it) + " · " + it.Studio.Lead
}

func studioOrdersPhone(cx *core.Scope, p ordersPage) core.Node {
	app, open := p.app, p.app.Shell.StudioOrder
	operating := core.NewSignal(cx, false)
	// One order was opened from elsewhere, or the page mounts again with the one it showed.
	cx.Effect(func() {
		id := open.Get()
		if id == "" || !p.game.Ready.Get() {
			return
		}
		it := p.find(id)
		cx.Untrack(func() {
			switch {
			case it.Studio == nil:
				open.Set("")
			case p.current().ID != id && !p.ordering.Get():
				p.show(it)
			}
		})
	})
	back := func() bool {
		return core.Untracked(cx, func() bool {
			switch {
			case p.ordering.Get():
				p.ordering.Set(false)
				if id := open.Get(); id != "" {
					p.show(p.find(id))
				}
			case open.Get() != "" && p.section.Get() != "":
				p.section.Set("")
			case open.Get() != "":
				p.revising.Set("")
				open.Set("")
				if app.Shell.StudioOrderOnly {
					app.Shell.StudioOrderOnly = false
					app.Shell.MobileBack()
				}
			case operating.Get():
				operating.Set(false)
			default:
				return false
			}
			return true
		})
	}
	up := func() { back() }
	form := p.ordering.Get
	mission := func() bool { return !form() && open.Get() != "" }
	operations := func() bool { return !form() && !mission() && operating.Get() }
	list := func() bool { return !form() && !mission() && !operating.Get() }
	cx.OnBackPressWith(back, core.BackOptions{Takes: func() bool { return core.Untracked(cx, func() bool { return !list() }) }})
	leave := func() { app.Shell.MobileBack() }
	hidden := func(shown func() bool) func() core.Style {
		return func() core.Style {
			if !shown() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}
	}
	return core.View{TestID: "studio-terminal", Style: phone.Fill, Children: []core.Node{
		// The list and the operations keep their place while a page lies over them.
		core.View{Style: phone.Fill, StyleFunc: hidden(list), Children: []core.Node{ordersList(cx, p, leave, func() { operating.Set(true) })}},
		core.Show{When: operating.Get, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill, StyleFunc: hidden(operations), Children: []core.Node{p.operations(cx, operations, up)}}
		}},
		core.Show{When: mission, Then: func(cx *core.Scope) core.Node { return orderPage(cx, p, up) }},
		core.Show{When: form, Then: func(cx *core.Scope) core.Node { return p.form.page(cx, up) }},
	}}
}

func ordersList(cx *core.Scope, p ordersPage, leave, operate func()) core.Node {
	app, game := p.app, p.game
	colors := phone.ColorsOf(cx)
	groups := core.NewMemoFunc(cx, func() [orderGroups][]protocol.BotItem { return groupOrders(officeItems(p.items(), "")) }, func(a, b [orderGroups][]protocol.BotItem) bool { return false }).Get
	total := func() int { return len(officeItems(p.items(), "")) }
	unsent := func() bool { return !phone.Online(app) || game.Busy.Get() }
	add := func() string { return locales.PhoneNewOrder(cx) }
	refreshing := core.NewSignal(cx, false)
	// The host's answer sets the items, and one that never comes ends the spinner after the request's own limit.
	cx.Effect(func() { app.Bots.StudioItems.Get(); cx.Untrack(func() { refreshing.Set(false) }) })
	refresh := func() {
		refreshing.Set(true)
		game.Refresh()
		cx.AfterFunc(12*time.Second, func() { refreshing.Set(false) })
	}
	row := func(group orderGroup) func(*core.Scope, func() protocol.BotItem, func() int) core.Node {
		return func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
			id := item().ID
			r := phone.OrderRow{
				TestID: "studio-item-" + id,
				Avatar: phone.Avatar{Name: func() string { return item().Studio.Lead }, Badge: func() phone.Badge { return orderBadge(app, item()) }},
				Title:  func() string { return item().Title },
				Detail: func() string { return p.detail(item()) },
				Place: func() string {
					switch it := item(); group {
					case ordersAccepted:
						return it.UpdatedAt.Local().Format("01/02 15:04")
					case ordersStopped:
						return p.department(it)
					default:
						return orderPhase(cx, app, it)
					}
				},
				LabelFunc: func() string {
					it := item()
					return it.Title + ", " + orderPhase(cx, app, it) + ", " + p.detail(it)
				},
				OnPress: func() { p.reveal(item()) },
			}
			switch group {
			case ordersNeedYou:
				r.Below = core.Dynamic(func(cx *core.Scope) core.Node {
					buttons := []core.Node{phone.Button{TestID: "studio-open-" + id, Text: func() string { return locales.ShellOpen(cx) }, Grow: true, OnPress: func() { p.reveal(item()) }}}
					// Accepting a proposed next round only settles this one, so that choice is made on the order's page, which explains it.
					if inReview(item()) && !settles(item()) {
						buttons = append(buttons, phone.Button{TestID: "studio-accept-" + id, Kind: phone.Primary, Text: func() string { return locales.PhoneAccept(cx) }, Grow: true,
							Disabled: func() bool { return unsent() || !acceptable(item()) }, OnPress: func() { game.Accept(item()) }})
					}
					return phone.Buttons(buttons...)
				})
			case ordersStopped:
				r.Action = &phone.RowAction{TestID: "studio-resume-" + id, Text: func() string { return locales.BotsResume(cx) }, Shown: func() bool { return item().Studio.Phase == "stopped" && !item().Studio.BudgetReached() }, Disabled: unsent, OnPress: func() { game.Control(item(), "resume", "") }}
			}
			return phone.Lined(cx, r)
		}
	}
	section := func(group orderGroup, label func(*core.Scope) string) core.Node {
		return core.Show{When: func() bool { return len(groups()[group]) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.SectionHeader(cx, func() string { return label(cx) }, func() string { return fmt.Sprint(len(groups()[group])) }),
				core.View{Children: []core.Node{core.Each(func() []protocol.BotItem { return groups()[group] }, func(it protocol.BotItem) string { return it.ID }, row(group))}},
			}
		}}
	}
	rows := phone.Column("studio-history",
		section(ordersNeedYou, locales.InboxNeedsYou), section(ordersWorking, locales.InboxWorking), section(ordersStopped, locales.StudioStopped),
		section(ordersQueued, locales.StudioPoolWaiting), section(ordersAccepted, locales.StudioAccepted), section(ordersClosed, locales.AgentStatusClosed))
	rows.OnRefresh, rows.Refreshing = refresh, refreshing.Get
	centered := phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 14, Padding: core.All(32)})
	return core.View{Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.PhoneOrders(cx) }, leave, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
			phone.HeaderText(cx, "studio-operations", func() string { return locales.StudioOperations(cx) }, operate),
			phone.IconButton{TestID: "studio-new-order", Icon: lucide.Plus, Label: add, Disabled: func() bool { return !phone.Online(app) }, OnPress: p.newOrder},
		}}),
		core.Show{When: func() bool { return total() > 0 }, Then: func(*core.Scope) core.Node { return rows }, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: game.Ready.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "studio-orders-empty", Style: centered, Children: []core.Node{
					theme.Icon(lucide.ClipboardList, 40, colors.Faint),
					phone.Label(func() string { return locales.StudioEmpty(cx) }, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(280)}), colors.Muted, 0),
					phone.Button{TestID: "studio-first-order", Text: add, Disabled: func() bool { return !phone.Online(app) }, OnPress: p.newOrder},
				}}
			}, Else: func(*core.Scope) core.Node {
				return core.View{Style: centered, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Faint}}}
			}}
		}},
	}}
}

// orderPage is one mission: who leads it, what they were told, what waits for the owner, and the rest as rows. A part of it, its tasks or checks, takes its place under the same header.
func orderPage(cx *core.Scope, p ordersPage, back func()) core.Node {
	colors := phone.ColorsOf(cx)
	it := p.current
	title := func() string {
		m := it().Studio
		if m == nil {
			return locales.PhoneOrder(cx)
		}
		switch p.section.Get() {
		case "tasks":
			if m.NativeSwarm {
				return locales.StudioNativeBoard(cx)
			}
			return locales.StudioTasks(cx)
		case "checks":
			return locales.StudioCheck(cx)
		case "team":
			return locales.StudioDesk(cx)
		case "handoffs":
			if m.Kickoff {
				return locales.StudioMinutes(cx)
			}
			if len(m.Resources) > 0 {
				return locales.StudioLessons(cx)
			}
			return locales.StudioHandoffs(cx)
		case "strategy":
			return locales.StudioStrategy(cx)
		}
		return locales.PhoneOrder(cx)
	}
	head := core.Show{When: func() bool { return p.section.Get() == "" && it().Studio != nil }, Then: func(cx *core.Scope) core.Node {
		mission := func(read func(protocol.BotItem) string) func() string {
			return func() string {
				if it().Studio == nil {
					return ""
				}
				return read(it())
			}
		}
		lead := mission(func(it protocol.BotItem) string { return it.Studio.Lead })
		return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14}, Children: []core.Node{
				phone.Avatar{Name: lead, Size: 52, Badge: func() phone.Badge { return orderBadge(p.app, it()) }},
				core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: []core.Node{
						phone.Label(lead, phone.TypePerson.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
						phone.Label(mission(func(it protocol.BotItem) string { return orderPhase(cx, p.app, it) }), phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(55)}), colors.Faint, 1),
					}},
					phone.Label(mission(p.place), phone.TypeBody, colors.Muted, 1),
				}},
			}},
			phone.Label(mission(func(it protocol.BotItem) string { return it.Title }), phone.TypeName, colors.Text, 0),
			core.Show{When: p.complete, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "studio-trophy", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{theme.Icon(lucide.CircleCheck, 18, colors.Up), phone.Label(func() string { return locales.StudioTrophy(cx) }, phone.TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Muted, 0)}}
			}},
		}}
	}}
	return core.View{TestID: "studio-order", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, title, back, nil),
		// Another part of the mission starts at its top.
		core.Dynamic(func(cx *core.Scope) core.Node {
			p.section.Get()
			return phone.Column("studio-order-page", core.View{Style: core.Style{Gap: 14, Padding: core.Edges{Top: 6, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{head, p.desk}})
		}),
	}}
}

// missionParts are what a mission's detail holds, in the order its page shows them.
type missionParts struct {
	story             core.Node
	facts             []core.Node
	verdict, shipping core.Node
	links, tools      []core.Node
	stop              core.Node
}

func phoneMission(cx *core.Scope, m missionParts) core.Node {
	var said []core.Node
	if m.story != nil {
		said = append(said, m.story)
	}
	said = append(said, m.facts...)
	if m.verdict != nil {
		said = append(said, m.verdict)
	}
	if m.shipping != nil {
		said = append(said, m.shipping)
	}
	rows := slices.Concat(m.links, m.tools)
	if m.stop != nil {
		rows = append(rows, m.stop)
	}
	return core.View{Style: core.Style{Gap: 14}, Children: []core.Node{
		core.View{Style: core.Style{Gap: 10}, Children: phoneRows(cx, said)},
		phone.OrderBleed(phone.OrderRule(cx), phone.Actions(cx, rows...)),
	}}
}

func phoneDecision(cx *core.Scope, app *state.AppState, game *state.StudioState, it protocol.BotItem, blocked bool, revise func()) core.Node {
	unsent := func() bool { return !phone.Online(app) || game.Busy.Get() }
	return core.View{Style: core.Style{Padding: core.Edges{Top: 4}}, Children: []core.Node{phone.Buttons(
		phone.Button{TestID: "studio-return", Grow: true, Text: func() string { return locales.StudioReturn(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: revise},
		phone.Button{TestID: "studio-accept", Kind: phone.Primary, Grow: true, Text: func() string {
			if settles(it) {
				return locales.StudioSettleOnly(cx)
			}
			return locales.PhoneAccept(cx)
		}, Disabled: func() bool { return blocked || unsent() }, OnPress: func() { game.Accept(it) }},
	)}}
}

// phoneAsked leads to the chat of the agent that waits for a permission or an answer.
func phoneAsked(cx *core.Scope, app *state.AppState, it protocol.BotItem) core.Node {
	return core.View{Style: core.Style{Padding: core.Edges{Top: 4}}, Children: []core.Node{phone.Button{TestID: "studio-answer", Kind: phone.Primary, Text: func() string {
		if asks(app, it) {
			return locales.StudioControlReply(cx)
		}
		return locales.PhoneAnswerRequest(cx)
	}, OnPress: func() {
		if !app.OpenAgent(it.Studio.ActiveID) {
			app.OpenWorkspacePane(it.WorkspaceID, state.PaneChat)
			app.SelectAgent(it.Studio.ActiveID)
		}
	}}}}
}

func phoneRevision(cx *core.Scope, app *state.AppState, game *state.StudioState, note *core.Signal[string], send, cancel func()) core.Node {
	return core.View{Style: core.Style{Gap: 9, Padding: core.Edges{Top: 4}}, Children: []core.Node{
		phone.OrderField{TestID: "studio-feedback", Label: func() string { return locales.StudioFeedback(cx) }, Hint: func() string { return locales.StudioFeedbackHint(cx) }, Value: note.Get, OnChange: note.Set, Multiline: true},
		phone.Buttons(
			phone.Button{TestID: "studio-cancel-return", Grow: true, Text: func() string { return locales.ActionCancel(cx) }, OnPress: cancel},
			phone.Button{TestID: "studio-resubmit", Kind: phone.Primary, Grow: true, Text: func() string { return locales.StudioResubmit(cx) }, Busy: game.Busy.Get,
				Disabled: func() bool { return strings.TrimSpace(note.Get()) == "" || !game.Ready.Get() || !phone.Online(app) }, OnPress: send},
		),
	}}
}

func phoneStopped(cx *core.Scope, app *state.AppState, game *state.StudioState, it protocol.BotItem, revise, resume func()) core.Node {
	// Work that used up its budget goes on by raising it, which is offered above.
	kind := phone.Primary
	if it.Studio.BudgetReached() {
		kind = phone.Secondary
	}
	return core.View{Style: core.Style{Padding: core.Edges{Top: 4}}, Children: []core.Node{phone.Buttons(
		phone.Button{TestID: "studio-retry", Grow: true, Text: func() string { return locales.StudioRetry(cx) }, OnPress: revise},
		phone.Button{TestID: "studio-resume", Kind: kind, Grow: true, Text: func() string { return locales.BotsResume(cx) }, Busy: game.Busy.Get, Disabled: func() bool { return !phone.Online(app) }, OnPress: resume},
	)}}
}

// phoneTeam lists a mission's people. The one picked shows what they were given or said, and where to find them.
func phoneTeam(cx *core.Scope, it protocol.BotItem, names []string, picked int, pick func(int), story core.Node, tools []core.Node) core.Node {
	var rows []core.Node
	for i, name := range names {
		if name == "" {
			continue
		}
		role := func() string { return locales.StudioTeamLeader(cx) }
		if i > 0 {
			role = func() string { return it.Studio.Hires[i-1].Role }
		}
		badge := phone.NoBadge
		agent := it.AgentID
		if i > 0 {
			agent = it.Studio.Hires[i-1].AgentID
		}
		if agent != "" && agent == it.Studio.ActiveID && it.Status == protocol.BotItemInProgress {
			badge = phone.Working
		}
		rows = append(rows, phone.OrderBleed(phone.OrderRow{TestID: fmt.Sprintf("studio-npc-%d", i), Avatar: phone.Avatar{Name: func() string { return name }, Badge: func() phone.Badge { return badge }}, Title: func() string { return name }, Detail: role, Selected: func() bool { return i == picked }, OnPress: func() { pick(i) }}))
		if i == picked {
			if story != nil {
				rows = append(rows, core.View{Style: core.Style{Padding: core.Edges{Left: phone.TextEdge - phone.Inset, Bottom: 8}}, Children: []core.Node{story}})
			}
			rows = append(rows, phone.OrderBleed(phone.Actions(cx, tools...)))
		}
		rows = append(rows, phone.OrderBleed(phone.OrderRule(cx)))
	}
	return core.View{Children: rows}
}
