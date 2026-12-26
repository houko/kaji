package orders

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
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneLook is a phone page's: rows a finger can press under one another, and the page's own type and colors. The office's sizes say how loud a text is there, which picks the phone's type.
func PhoneLook(cx *core.Scope, app *state.AppState, game *state.StudioState) companydata.MissionLook {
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
	return companydata.MissionLook{
		Small: action(false, nil), Act: action(false, unsent), Danger: action(true, unsent),
		Line: func(children ...core.Node) core.Node { return phone.OrderBleed(phone.Card(cx, "", children...)) },
		Block: func(id string, children []core.Node) core.Node {
			return core.View{TestID: id, Style: core.Style{Gap: 6}, Children: append(children, phone.OrderBleed(phone.OrderRule(cx)))}
		},
		Say: func(text func() string, size core.Points, weight core.FontWeight, tint func() core.Color) core.Node {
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
		Prose: func(t core.Text) core.Node {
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
		Field: func(in motion.Input) core.Node {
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
		Run: func(a motion.Action) core.Node {
			return phone.Button{TestID: a.TestID, Kind: phone.Primary, Text: a.TextFunc, Busy: a.Busy, Disabled: func() bool { return !phone.Online(app) || a.Disabled() }, OnPress: a.OnPress}
		},
		Quote: func(children ...core.Node) core.Node { return core.View{Style: core.Style{Gap: 6}, Children: children} },
		Rows:  func(nodes ...core.Node) []core.Node { return phoneRows(cx, nodes) },
		Bad:   colors.Danger, Good: colors.Up,
	}
}

// phoneRows puts the actions among a page's nodes in cards, the ones that follow each other in one.
func phoneRows(cx *core.Scope, nodes []core.Node) (out []core.Node) {
	var run []core.Node
	flush := func() {
		if len(run) > 0 {
			out, run = append(out, phone.OrderBleed(phone.Card(cx, "", run...))), nil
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

func PhoneQueueIcon(action string) func() *core.SVG {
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

func InReview(it protocol.BotItem) bool {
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

// asks reports whether a mission waits for an answer to its session's question rather than for a yes or no.
func asks(app *state.AppState, it protocol.BotItem) bool {
	return it.Studio.Phase != "review" && slices.ContainsFunc(app.Sessions.Get(), func(a protocol.SessionSnapshot) bool {
		return a.ID == it.Studio.ActiveID && len(a.PendingPermissions) == 0 && len(a.PendingQuestions) > 0
	})
}

func orderPhase(cx *core.Scope, app *state.AppState, it protocol.BotItem) string {
	switch {
	case it.Studio == nil:
		return ""
	case InReview(it):
		return locales.AttentionReady(cx)
	case it.Status == protocol.BotItemNeedsYou && it.Studio.Phase != "stopped" && it.Studio.Phase != "queue-error":
		if asks(app, it) {
			return locales.SidebarStatusQuestion(cx)
		}
		return locales.SidebarStatusApproval(cx)
	}
	return companydata.StudioPhase(cx, it)
}

// OrdersPage is what the phone's pages of missions read and do.
type OrdersPage struct {
	App          *state.AppState
	Game         *state.StudioState
	Items        func() []protocol.BotItem
	Find         func(string) protocol.BotItem
	Current      func() protocol.BotItem
	Show, Reveal func(protocol.BotItem)
	Department   func(protocol.BotItem) string
	ProjectLabel func(string) string
	Section      *core.Signal[string]
	Revising     *core.Signal[string]
	NewOrder     func()
	Complete     func() bool
	Desk         core.Node
	Form         OrderForm
	// operations is the page of the company's operations, which Team opens.
	Operations func(cx *core.Scope, back func()) core.Node
}

// BindRoutes keeps the selected mission and editing state in sync with the navigation stack.
func (p *OrdersPage) BindRoutes(cx *core.Scope) {
	// The missions stay out of the way of what lies over them: a revision left with its page is dropped, and a mission that opens becomes the current one.
	cx.Effect(func() {
		if slices.ContainsFunc(p.App.Shell.PhoneRoutes(), func(r state.PhoneRoute) bool { return r.Page == state.PhoneOrders || r.Page == state.PhoneOrder }) {
			return
		}
		cx.Untrack(func() { p.Revising.Set("") })
	})
	cx.Effect(func() {
		id := p.App.Shell.StudioOrder.Get()
		// An order being written over the mission's page has the form until it is sent or left.
		if p.Form.Ordering.Get() || id == "" || !p.Game.Ready.Get() {
			return
		}
		it := p.Find(id)
		cx.Untrack(func() {
			switch {
			case it.Studio == nil:
				p.App.Shell.StudioOrder.Set("")
			case p.Current().ID != id:
				p.Show(it)
			}
		})
	})
}

func (p OrdersPage) place(it protocol.BotItem) string {
	return p.ProjectLabel(it.Studio.ProjectID) + " · " + p.Department(it)
}

func (p OrdersPage) detail(it protocol.BotItem) string {
	if (it.Studio.Phase == "stopped" || it.Studio.Phase == "queue-error") && it.WaitReason != "" {
		return it.WaitReason
	}
	return p.place(it) + " · " + it.Studio.Lead
}

// page is the company's missions.
func (p OrdersPage) Page(cx *core.Scope) core.Node {
	return core.View{TestID: "studio-terminal", Style: phone.Fill, Children: []core.Node{ordersList(cx, p, phone.Back(cx, p.App))}}
}

// face is the portrait of who sits on a mission's seat: 0 for its lead, whose name is on it, then its hires (tracked).
func (p OrdersPage) face(it protocol.BotItem, seat int, name string) string {
	return seatFace(p.Game, it, seat, name)
}

func seatFace(game *state.StudioState, it protocol.BotItem, seat int, name string) string {
	id := it.StudioEmployeeID(seat)
	if i := slices.IndexFunc(game.Staff.Get(), func(e protocol.StudioEmployee) bool { return e.ID == id && id != "" }); i >= 0 {
		return phone.Face(game.Staff.Get()[i])
	}
	room := ""
	if it.Studio != nil {
		room = it.Studio.Room
	}
	return phone.LeadFace(room, name)
}

// order is the page of the current mission, with a part of it as a level.
func (p OrdersPage) Order(cx *core.Scope) core.Node {
	phone.InPage(cx, func() bool { return p.Section.Get() != "" }, func() { p.Section.Set("") })
	cx.Cleanup(func() { p.Revising.Set("") })
	return orderPage(cx, p, phone.Back(cx, p.App))
}

func ordersList(cx *core.Scope, p OrdersPage, leave func()) core.Node {
	app, game := p.App, p.Game
	colors := phone.ColorsOf(cx)
	groups := core.NewMemoFunc(cx, func() [orderGroups][]protocol.BotItem { return groupOrders(companydata.OfficeItems(p.Items(), "")) }, func(a, b [orderGroups][]protocol.BotItem) bool { return false }).Get
	total := func() int { return len(companydata.OfficeItems(p.Items(), "")) }
	unsent := func() bool { return !phone.Online(app) || game.Busy.Get() }
	add := func() string { return locales.PhWorkNewTask(cx) }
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
				Avatar: phone.FaceAvatar{Face: func() string { return p.face(item(), 0, item().Studio.Lead) }, Badge: func() phone.Badge { return orderBadge(app, item()) }},
				Title:  func() string { return item().Title },
				Detail: func() string { return p.detail(item()) },
				Place: func() string {
					switch it := item(); group {
					case ordersAccepted:
						return it.UpdatedAt.Local().Format("01/02 15:04")
					case ordersStopped:
						return p.Department(it)
					default:
						return orderPhase(cx, app, it)
					}
				},
				LabelFunc: func() string {
					it := item()
					return it.Title + ", " + orderPhase(cx, app, it) + ", " + p.detail(it)
				},
				OnPress: func() { p.Reveal(item()) },
			}
			switch group {
			case ordersNeedYou:
				r.Below = core.Dynamic(func(cx *core.Scope) core.Node {
					buttons := []core.Node{phone.Button{TestID: "studio-open-" + id, Text: func() string { return locales.ShellOpen(cx) }, Grow: true, OnPress: func() { p.Reveal(item()) }}}
					// Accepting a proposed next round only settles this one, so that choice is made on the order's page, which explains it.
					if InReview(item()) && !settles(item()) {
						buttons = append(buttons, phone.Button{TestID: "studio-accept-" + id, Kind: phone.Primary, Text: func() string { return locales.PhoneAccept(cx) }, Grow: true,
							Disabled: func() bool { return unsent() || !companydata.Acceptable(item()) }, OnPress: func() { game.Accept(item()) }})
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
		section(ordersQueued, locales.StudioPoolWaiting), section(ordersAccepted, locales.StudioAccepted), section(ordersClosed, locales.SessionStatusClosed))
	rows.OnRefresh, rows.Refreshing = refresh, refreshing.Get
	return core.View{Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.PhWorkOrders(cx) }, leave, phone.IconButton{TestID: "studio-new-order", Icon: lucide.SquarePen, Tint: colors.Text, Label: add, Disabled: func() bool { return !phone.Online(app) }, OnPress: p.NewOrder}),
		core.Show{When: func() bool { return total() > 0 }, Then: func(*core.Scope) core.Node { return rows }, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: game.Ready.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "studio-orders-empty", Style: phone.Fill, Children: []core.Node{phone.EmptyList(cx, lucide.ClipboardList, func() string { return locales.StudioEmpty(cx) },
					phone.Button{TestID: "studio-first-order", Text: add, Disabled: func() bool { return !phone.Online(app) }, OnPress: p.NewOrder})}}
			}, Else: func(cx *core.Scope) core.Node {
				// Nothing loads while the computer is away.
				return core.Show{When: func() bool { return phone.Online(app) }, Then: func(*core.Scope) core.Node {
					return core.View{Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Faint}}}
				}, Else: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
			}}
		}},
	}}
}

// orderPage is one mission: who leads it, what they were told, what waits for the owner, and the rest as rows. A part of it, its tasks or checks, takes its place under the same header.
func orderPage(cx *core.Scope, p OrdersPage, back func()) core.Node {
	colors := phone.ColorsOf(cx)
	it := p.Current
	title := func() string {
		m := it().Studio
		if m == nil {
			return locales.PhoneOrder(cx)
		}
		switch p.Section.Get() {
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
	head := core.Show{When: func() bool { return p.Section.Get() == "" && it().Studio != nil }, Then: func(cx *core.Scope) core.Node {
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
				phone.FaceAvatar{Face: func() string { return p.face(it(), 0, lead()) }, Size: phone.AvatarStrip, Badge: func() phone.Badge { return orderBadge(p.App, it()) }},
				core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: []core.Node{
						phone.Label(lead, phone.TypePerson.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
						phone.Label(mission(func(it protocol.BotItem) string { return orderPhase(cx, p.App, it) }), phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(55)}), colors.Faint, 1),
					}},
					phone.Label(mission(p.place), phone.TypeBody, colors.Muted, 1),
				}},
			}},
			phone.Label(mission(func(it protocol.BotItem) string { return it.Title }), phone.TypeName, colors.Text, 0),
			core.Show{When: p.Complete, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "studio-trophy", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{theme.Icon(lucide.CircleCheck, 18, colors.Up), phone.Label(func() string { return locales.StudioTrophy(cx) }, phone.TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Muted, 0)}}
			}},
		}}
	}}
	return core.View{TestID: "studio-order", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, title, back, nil),
		// Another part of the mission starts at its top.
		core.Dynamic(func(cx *core.Scope) core.Node {
			p.Section.Get()
			return phone.Column("studio-order-page", core.View{Style: core.Style{Gap: 14, Padding: core.Edges{Top: 6, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{head, p.Desk}})
		}),
	}}
}

// MissionParts are what a mission's detail holds, in the order its page shows them.
type MissionParts struct {
	Story             core.Node
	Facts             []core.Node
	Verdict, Shipping core.Node
	Links, Tools      []core.Node
	Stop              core.Node
}

func PhoneMission(cx *core.Scope, m MissionParts) core.Node {
	var said []core.Node
	if m.Story != nil {
		said = append(said, m.Story)
	}
	said = append(said, m.Facts...)
	if m.Verdict != nil {
		said = append(said, m.Verdict)
	}
	if m.Shipping != nil {
		said = append(said, m.Shipping)
	}
	rows := slices.Concat(m.Links, m.Tools)
	if m.Stop != nil {
		rows = append(rows, m.Stop)
	}
	return core.View{Style: core.Style{Gap: 14}, Children: []core.Node{
		core.View{Style: core.Style{Gap: 10}, Children: phoneRows(cx, said)},
		phone.OrderBleed(phone.Card(cx, "", rows...)),
	}}
}

func PhoneDecision(cx *core.Scope, app *state.AppState, game *state.StudioState, it protocol.BotItem, blocked bool, revise func()) core.Node {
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

// PhoneAsked leads to the chat of the session that waits for a permission or an answer.
func PhoneAsked(cx *core.Scope, app *state.AppState, it protocol.BotItem) core.Node {
	return core.View{Style: core.Style{Padding: core.Edges{Top: 4}}, Children: []core.Node{phone.Button{TestID: "studio-answer", Kind: phone.Primary, Text: func() string {
		if asks(app, it) {
			return locales.StudioControlReply(cx)
		}
		return locales.PhoneAnswerRequest(cx)
	}, OnPress: func() {
		if !app.OpenSession(it.Studio.ActiveID) {
			app.OpenWorkspacePane(it.WorkspaceID, state.PaneChat)
			app.SelectSession(it.Studio.ActiveID)
		}
	}}}}
}

func PhoneRevision(cx *core.Scope, app *state.AppState, game *state.StudioState, note *core.Signal[string], send, cancel func()) core.Node {
	return core.View{Style: core.Style{Gap: 9, Padding: core.Edges{Top: 4}}, Children: []core.Node{
		phone.OrderField{TestID: "studio-feedback", Label: func() string { return locales.StudioFeedback(cx) }, Hint: func() string { return locales.StudioFeedbackHint(cx) }, Value: note.Get, OnChange: note.Set, Multiline: true},
		phone.Buttons(
			phone.Button{TestID: "studio-cancel-return", Grow: true, Text: func() string { return locales.ActionCancel(cx) }, OnPress: cancel},
			phone.Button{TestID: "studio-resubmit", Kind: phone.Primary, Grow: true, Text: func() string { return locales.StudioResubmit(cx) }, Busy: game.Busy.Get,
				Disabled: func() bool { return strings.TrimSpace(note.Get()) == "" || !game.Ready.Get() || !phone.Online(app) }, OnPress: send},
		),
	}}
}

func PhoneStopped(cx *core.Scope, app *state.AppState, game *state.StudioState, it protocol.BotItem, revise, resume func()) core.Node {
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

// MissionTeam lists a mission's people. The one picked shows what they were given or said, and where to find them.
func MissionTeam(cx *core.Scope, game *state.StudioState, it protocol.BotItem, names []string, picked int, pick func(int), story core.Node, tools []core.Node) core.Node {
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
		session := it.SessionID
		if i > 0 {
			session = it.Studio.Hires[i-1].SessionID
		}
		if session != "" && session == it.Studio.ActiveID && it.Status == protocol.BotItemInProgress {
			badge = phone.Working
		}
		rows = append(rows, phone.OrderBleed(phone.OrderRow{TestID: fmt.Sprintf("studio-npc-%d", i), Avatar: phone.FaceAvatar{Face: func() string { return seatFace(game, it, i, name) }, Badge: func() phone.Badge { return badge }}, Title: func() string { return name }, Detail: role, Selected: func() bool { return i == picked }, OnPress: func() { pick(i) }}))
		if i == picked {
			if story != nil {
				rows = append(rows, core.View{Style: core.Style{Padding: core.Edges{Left: phone.TextEdge - phone.Inset, Bottom: 8}}, Children: []core.Node{story}})
			}
			rows = append(rows, phone.OrderBleed(phone.Card(cx, "", tools...)), core.View{Style: core.Style{Height: core.Pt(12)}})
		}
		rows = append(rows, phone.OrderBleed(phone.OrderRule(cx)))
	}
	return core.View{Children: rows}
}
