package pages

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The pages PhoneTeamDetail knows.
const (
	teamGroups     = "groups"
	teamOperations = "operations"
	teamHire       = "hire"
)

// workLooks is how many portraits there are to pick from (phone.Face).
const workLooks = 6

// workTeam is everyone who works for the company, whether the host keeps them as an employee or as a bot.
type workTeam struct {
	app    *state.AppState
	desk   *orderui.ControlPhone
	orders orderui.OrdersPage
}

// teamRoom is a department and who sits there, by ID.
type teamRoom struct {
	Key, Name string
	People    []string
}

// PhoneTeam is the Team tab: the company's orders, groups and operations, and its people and bots by department.
func PhoneTeam(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
	t := workTeam{app: app, desk: s.Control, orders: s.Orders}
	return phone.TabPage(cx, t.page)
}

func (t workTeam) page(cx *core.Scope) core.Node {
	app := t.app
	searching, query := core.NewSignal(cx, false), core.NewSignal(cx, "")
	search := func(on bool) {
		searching.Set(on)
		query.Set("")
	}
	phone.InPage(cx, searching.Get, func() { search(false) })
	find := func() string { return locales.PhWorkFind(cx) }
	rooms := core.NewMemoFunc(cx, func() []teamRoom { return t.rooms(cx, strings.ToLower(strings.TrimSpace(query.Get()))) }, func(a, b []teamRoom) bool {
		return slices.EqualFunc(a, b, func(a, b teamRoom) bool {
			return a.Key == b.Key && a.Name == b.Name && slices.Equal(a.People, b.People)
		})
	}).Get
	list := phone.KeepOffset(cx, phone.Column("team-list",
		core.Show{When: func() bool { return !searching.Get() }, Then: t.tiles},
		core.EachFunc(rooms, func(r teamRoom) string { return r.Key }, equalTeamRoom, func(cx *core.Scope, room func() teamRoom, _ func() int) core.Node {
			return core.View{Children: []core.Node{
				phone.SectionHeader(cx, func() string { return room().Name }, nil),
				core.Each(func() []string { return room().People }, func(id string) string { return id }, func(cx *core.Scope, id func() string, _ func() int) core.Node {
					return t.person(cx, id())
				}),
			}}
		}),
		core.Show{When: func() bool { return len(rooms()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Label(func() string { return locales.CommandNoResults(cx) }, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(28, 0), TextAlign: core.TextAlignCenter}), phone.ColorsOf(cx).Muted, 2))
			}, Else: func(cx *core.Scope) core.Node { return t.nobody(cx) }}
		}},
	))
	list.OnRefresh = func() {
		app.Bots.Refresh()
		t.desk.Deps.Game.Refresh()
	}
	return core.View{TestID: "team-surface", Style: phone.Fill, Children: []core.Node{
		phone.TabHeader(cx, app, func() string { return locales.PhoneTeam(cx) },
			phone.IconButton{TestID: "team-search", Icon: lucide.Search, Tint: phone.ColorsOf(cx).Text, Label: find, OnPress: func() { search(!searching.GetUntracked()) }},
			t.add(cx)),
		core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
			return phone.FilterField(cx, "team-search-field", query.Get, query.Set, find, func() { search(false) })
		}},
		list,
	}}
}

// nobody stands in for a company without anyone in it, or one the app has not read.
func (t workTeam) nobody(cx *core.Scope) core.Node {
	app := t.app
	return core.Show{When: func() bool { return phone.Online(app) }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: app.Bots.Enabled, Then: func(cx *core.Scope) core.Node {
			return phone.EmptyList(cx, lucide.UsersRound, func() string { return locales.BotsEmptyTitle(cx) },
				phone.Button{TestID: "bots-empty-new-btn", Kind: phone.Primary, Text: func() string { return locales.PhWorkNewBot(cx) }, OnPress: func() { app.Bots.OpenNewBot("templates") }},
				phone.Button{TestID: "bots-empty-import-btn", Text: func() string { return locales.BotsModalTabImport(cx) }, OnPress: func() { app.Bots.OpenNewBot("import") }})
		}}
	}, Else: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
}

// add is a person or a bot who joins the company, a group, or bots kept in a folder.
func (t workTeam) add(cx *core.Scope) core.Node {
	app := t.app
	open := core.NewSignal(cx, false)
	pick := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	title := func() string { return locales.PhWorkHire(cx) }
	away := func() bool { return !phone.Online(app) }
	return core.Group{
		phone.IconButton{TestID: "bots-add-open", Icon: lucide.UserRoundPlus, Tint: phone.ColorsOf(cx).Text, Label: title, OnPress: func() { open.Set(true) }},
		phone.Sheet{TestID: "bots-add", Open: open.Get, OnClose: func() { open.Set(false) }, Title: title, NoTitle: true, Children: []core.Node{phone.Actions(cx,
			phone.ActionRow{TestID: "team-hire", Icon: lucide.UserRoundPlus, Text: title, Disabled: func() bool { return away() || !t.desk.Deps.Game.Ready.Get() }, OnPress: pick(func() { app.Shell.OpenPhoneDetail(state.PhoneTeamDetail, teamHire) })},
			phone.ActionRow{TestID: "bots-header-new-btn", Icon: lucide.Bot, Text: func() string { return locales.PhWorkNewBot(cx) }, Disabled: away, OnPress: pick(func() { app.Bots.OpenNewBot("templates") })},
			phone.ActionRow{TestID: "bots-header-new-group-btn", Icon: lucide.UsersRound, Text: func() string { return locales.PhWorkNewGroup(cx) }, Disabled: away, OnPress: pick(func() { app.Bots.NewBotGroupOpen.Set(true) })},
			phone.ActionRow{TestID: "bots-header-import-btn", Icon: lucide.FolderInput, Text: func() string { return locales.BotsModalTabImport(cx) }, Disabled: away, OnPress: pick(func() { app.Bots.OpenNewBot("import") })},
		)}},
	}
}

// tiles lead to what belongs to the whole company.
func (t workTeam) tiles(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	items := func() []protocol.BotItem { return companydata.OfficeItems(t.orders.Items(), "") }
	accept := core.NewMemo(cx, func() int {
		n := 0
		for _, it := range items() {
			if orderui.InReview(it) {
				n++
			}
		}
		return n
	}).Get
	week := core.NewMemo(cx, func() int {
		now := cx.Now().Local()
		monday := time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+6)%7, 0, 0, 0, 0, time.Local)
		n := 0
		for _, it := range items() {
			if !it.CreatedAt.Before(monday) {
				n++
			}
		}
		return n
	}).Get
	tile := func(id string, icon phone.Icon, name func(*core.Scope) string, detail func() string, tint func() core.Color, press func()) core.Node {
		text := func() string { return name(cx) }
		return base.Button{TestID: "team-" + id, LabelFunc: func() string {
			if d := detail(); d != "" {
				return text() + ", " + d
			}
			return text()
		}, OnPress: func(core.PressEvent) { press() },
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(82), AlignItems: core.AlignStart, Padding: core.Symmetric(11, 12)}.Merge(phone.Rounded(phone.RadiusCard)),
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), Active: &core.Style{Background: colors.Surface3()}, FocusVisible: ui.FocusRing(2)}
			}, Children: []core.Node{
				theme.IconOf(icon, 21, colors.Text),
				phone.Label(text, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold, LineHeight: 20, Margin: core.Edges{Top: 3}}), colors.Text, 1),
				phone.Label(detail, phone.TypeMeta, tint, 2),
			}}
	}
	return core.View{Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 2}}, Children: []core.Node{
		tile("orders", lucide.ClipboardList, locales.PhWorkOrders, func() string {
			if n := accept(); n > 0 {
				return locales.PhWorkToAccept(cx, strconv.Itoa(n))
			}
			return ""
		}, colors.Waiting, t.app.Shell.OpenStudioOrders),
		tile("groups", lucide.MessageCircleMore, locales.PhWorkGroups, func() string {
			if n := len(t.app.Bots.Groups.Get()); n > 0 {
				return locales.PhWorkGroupCount(cx, n)
			}
			return ""
		}, colors.Muted, func() { t.app.Shell.OpenPhoneDetail(state.PhoneTeamDetail, teamGroups) }),
		tile("operations", lucide.ChartNoAxesColumn, locales.PhWorkOperations, func() string {
			if n := week(); n > 0 {
				return locales.PhWorkWeek(cx, strconv.Itoa(n))
			}
			return ""
		}, colors.Muted, func() { t.app.Shell.OpenPhoneDetail(state.PhoneTeamDetail, teamOperations) }),
	}}
}

// rooms are the departments with someone in them, floor by floor, narrowed by query (tracked). Bots of no department come last.
func (t workTeam) rooms(cx *core.Scope, query string) []teamRoom {
	type place struct {
		level int
		room  string
	}
	in := map[place][]string{}
	for _, e := range t.desk.Now() {
		if e.Standalone {
			continue
		}
		p := orderui.TeamPlace(e)
		if query != "" && !companydata.MatchControl(e, t.desk.Place(p.Room, p.Level), query) && !strings.Contains(strings.ToLower(e.TaskLabel), query) {
			continue
		}
		at := place{p.Level, p.Room}
		in[at] = append(in[at], e.ID)
	}
	var out []teamRoom
	for level := range t.desk.Deps.Floors() {
		for _, r := range companydata.Rooms {
			if people := in[place{level, r.ID}]; len(people) > 0 && r.ID != "lounge" {
				out = append(out, teamRoom{Key: fmt.Sprintf("%d-%s", level+1, r.ID), Name: t.desk.Place(r.ID, level), People: people})
			}
		}
	}
	var free []string
	for at, people := range in {
		if at.room == "lounge" {
			free = append(free, people...)
		}
	}
	if len(free) > 0 {
		slices.Sort(free)
		out = append(out, teamRoom{Key: "bots", Name: locales.BotsSectionTitle(cx), People: free})
	}
	return out
}

// row is what e does in Control's words, the most urgent when there is more than one (tracked).
func (t workTeam) row(e companydata.ControlEmployee) (out state.ControlRow, ok bool) {
	for _, r := range t.app.Control.Rows.Get() {
		if r.HostID != "" || (r.Staff.ID == "" || r.Staff.ID != e.ID) && (r.Bot.ID == "" || r.Bot.ID != e.BotID) {
			continue
		}
		if !ok || r.Kind < out.Kind {
			out, ok = r, true
		}
	}
	return out, ok
}

// teamLine is what somebody does now, as their row says it.
type teamLine struct {
	Badge phone.Badge
	Text  string
	// Waits and Failed color the text.
	Waits, Failed bool
}

// line says what e does now (tracked).
func (t workTeam) line(cx *core.Scope, e companydata.ControlEmployee) teamLine {
	r, ok := t.row(e)
	open := e.HasMission && e.MissionStatus != protocol.BotItemClosed
	work := ""
	if open {
		work = e.TaskLabel
	}
	if ok {
		work = cmp.Or(phone.RowWork(r), work)
	}
	out := teamLine{Badge: phone.RowBadge(r)}
	if !ok {
		out.Badge = phone.NoBadge
	}
	switch {
	case ok && r.Waits():
		out.Waits = true
		out.Text = locales.PhWorkWaitsApprove(cx, work)
		if len(r.Requests) > 0 {
			switch req := r.Requests[0]; req.Kind {
			case state.ControlAccept:
				out.Text = locales.PhWorkWaitsAccept(cx, work)
			case state.ControlQuestion:
				ask := req.Card.Question.Title
				if qs := req.Card.Question.Questions; len(qs) > 0 {
					ask = cmp.Or(qs[0].Question, ask)
				}
				out.Text = locales.PhWorkWaitsAnswer(cx, cmp.Or(ask, work))
			}
		}
	case ok && (r.Kind == state.AttentionFailed || r.Kind == state.AttentionUsageLimited):
		out.Failed, out.Text = true, locales.PhWorkFailedAt(cx, work)
	case ok && (r.Kind == state.AttentionWorking || r.Kind == state.AttentionReady), open:
		out.Text = work
		if !ok && (e.Status == companydata.CtrlWorking || e.Status == companydata.CtrlThinking) {
			out.Badge = phone.Working
		}
	case e.OffDuty:
		out.Text = locales.StudioOffDuty(cx)
	case e.StaffRecord == nil && botNamed(t.app, e.BotID).Paused:
		out.Text = locales.BotsPausedBadge(cx)
	default:
		out.Text = locales.PhWorkFree(cx)
	}
	return out
}

// open goes to e's conversation when there is one, else to the page about them.
func (t workTeam) open(e companydata.ControlEmployee) {
	switch r, ok := t.row(e); {
	case ok && (r.Session.ID != "" || r.Workspace.ID != ""):
		t.app.Control.Open(r)
	case e.SessionID != "" && t.app.OpenSession(e.SessionID):
	case e.StaffRecord == nil && e.BotID != "":
		t.app.Bots.SelectBot(e.BotID)
	default:
		t.app.Shell.OpenContact(e.ID)
	}
}

// person is the row of the one with id.
func (t workTeam) person(cx *core.Scope, id string) core.Node {
	colors := phone.ColorsOf(cx)
	emp := t.keep(cx, func() string { return id })
	line := core.NewMemo(cx, func() teamLine { return t.line(cx, emp()) }).Get
	first := core.Untracked(cx, emp)
	testID := "team-person-" + id
	if first.StaffRecord == nil && first.BotID != "" {
		testID = "bots-hub-row-" + botNamed(t.app, first.BotID).Handle
	}
	return orderui.WorkRow{
		TestID: testID,
		Avatar: phone.FaceAvatar{Size: phone.AvatarTeam, Face: func() string { return orderui.WorkFace(emp()) }, Badge: func() phone.Badge { return line().Badge }},
		Name:   func() string { return emp().Name },
		Detail: func() string { return line().Text },
		Label:  func() string { return emp().Name + ", " + line().Text },
		Tint: func() core.Color {
			switch l := line(); {
			case l.Waits:
				return colors.Waiting()
			case l.Failed:
				return colors.Danger()
			}
			return colors.Muted()
		},
		OnPress: func() { cx.Untrack(func() { t.open(emp()) }) },
	}
}

// keep reads the employee of id, and goes on with the one it had while a page or row on its way out has lost them.
func (t workTeam) keep(cx *core.Scope, id func() string) func() companydata.ControlEmployee {
	var kept companydata.ControlEmployee
	return core.NewMemoFunc(cx, func() companydata.ControlEmployee {
		if e, ok := t.desk.ByID()[id()]; ok {
			kept = e
		}
		return kept
	}, nil).Get
}

// PhoneTeamDetail is a page of the company's own, opened with ShellUIState.OpenPhoneDetail(state.PhoneTeamDetail, id). Every id it knows has its case here.
func PhoneTeamDetail(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio, id string) core.Node {
	t := workTeam{app: app, desk: s.Control, orders: s.Orders}
	switch id {
	case teamGroups:
		return phone.ListPage(cx, t.groups)
	case teamOperations:
		return phone.PushPage(cx, func(cx *core.Scope) core.Node { return s.Orders.Operations(cx, phone.Back(cx, app)) })
	}
	return phone.PushPage(cx, t.hire)
}

// groups are the chats several bots share.
func (t workTeam) groups(cx *core.Scope) core.Node {
	app, colors := t.app, phone.ColorsOf(cx)
	add := func() string { return locales.PhWorkNewGroup(cx) }
	away := func() bool { return !phone.Online(app) }
	list := phone.Column("team-group-list",
		core.EachFunc(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID }, screens.EqualBotGroup, func(cx *core.Scope, g func() protocol.BotGroup, _ func() int) core.Node {
			active := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot { return app.Bots.GroupActiveSessions(g().ID) }, nil).Get
			members := func() []protocol.Bot {
				var out []protocol.Bot
				for _, id := range g().MemberBotIDs {
					if b := botNamed(app, id); b.Name != "" {
						out = append(out, b)
					}
				}
				return out
			}
			return orderui.WorkRow{
				TestID: "bots-hub-group-" + g().ID,
				Avatar: groupFaces(cx, app, phone.AvatarTeam, members, func() phone.Badge {
					if slices.ContainsFunc(active(), func(a protocol.SessionSnapshot) bool { return len(a.PendingPermissions) > 0 }) {
						return phone.Approve
					} else if len(active()) > 0 {
						return phone.Working
					}
					return phone.NoBadge
				}),
				Name: func() string { return g().Name },
				Detail: func() string {
					var names []string
					for _, b := range members() {
						names = append(names, b.Name)
					}
					return strings.Join(names, " · ")
				},
				Tint:    colors.Muted,
				OnPress: func() { app.Bots.SelectGroup(g().ID) },
			}
		}),
		core.Show{When: func() bool { return len(app.Bots.Groups.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.EmptyList(cx, lucide.MessageCircleMore, func() string { return locales.PhWorkGroups(cx) }, phone.Button{TestID: "team-first-group", Text: add, Disabled: away, OnPress: func() { app.Bots.NewBotGroupOpen.Set(true) }})
		}},
	)
	list.OnRefresh = app.Bots.Refresh
	return core.View{TestID: "team-groups-page", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.PhWorkGroups(cx) }, phone.Back(cx, app), phone.IconButton{TestID: "team-new-group", Icon: lucide.Plus, Tint: colors.Text, Label: add, Disabled: away, OnPress: func() { app.Bots.NewBotGroupOpen.Set(true) }}),
		list,
	}}
}

// groupFaces are the first two members of a group, one over the other.
func groupFaces(cx *core.Scope, app *state.AppState, size core.Points, members func() []protocol.Bot, badge func() phone.Badge) core.Node {
	small := size * 2 / 3
	ground := phone.ColorsOf(cx).Background
	face := func(i int, at core.Style) core.Node {
		return core.Show{When: func() bool { return len(members()) > i }, Then: func(cx *core.Scope) core.Node {
			a := phone.FaceAvatar{Size: small, Face: func() string {
				if m := members(); i < len(m) {
					return phone.BotFace(app, m[i])
				}
				return phone.BotFace(app, protocol.Bot{})
			}}
			if i > 0 {
				a.Badge = badge
			}
			return core.View{Style: core.Style{Position: core.Absolute, Padding: core.All(2), CornerRadius: small/2 + 2}.Merge(at), StyleFunc: theme.Filled(ground), Children: []core.Node{a}}
		}}
	}
	return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), FlexShrink: core.NoShrink}, Children: []core.Node{
		face(0, core.Style{Left: core.Pt(-2), Top: core.Pt(-2)}), face(1, core.Style{Right: core.Pt(-2), Bottom: core.Pt(-2)}),
	}}
}

// hire takes somebody new into a department.
func (t workTeam) hire(cx *core.Scope) core.Node {
	app, d, colors := t.app, t.desk.Deps, phone.ColorsOf(cx)
	level, room := core.NewSignal(cx, d.FloorIndex.GetUntracked()), core.NewSignal(cx, "product")
	look := core.NewSignal(cx, 0)
	name, skill, provider, model := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	colleagues := func() []protocol.StudioEmployee { return screens.FloorStaff(d.Game.Staff.Get(), level.Get()) }
	core.Untracked(cx, func() bool { look.Set(protocol.DefaultStudioHireLook(room.Get(), colleagues())); return true })
	choosing := core.NewSignal(cx, false)
	off := func() bool {
		return !phone.Online(app) || d.Game.Busy.Get() || strings.TrimSpace(name.Get()) == "" || strings.TrimSpace(skill.Get()) == ""
	}
	back := phone.Back(cx, app)
	field := func(id string, label func(*core.Scope) string, value *core.Signal[string]) core.Node {
		text := func() string { return label(cx) }
		return phone.OrderField{TestID: id, Label: text, Value: value.Get, OnChange: value.Set}
	}
	faces := make([]core.Node, workLooks)
	for i := range faces {
		faces[i] = base.Button{TestID: "team-look-" + strconv.Itoa(i), LabelFunc: func() string { return locales.StudioLook(cx) + " " + strconv.Itoa(i+1) }, Selected: func() bool { return look.Get()%workLooks == i }, OnPress: func(core.PressEvent) { look.Set(i) },
			Style: core.Style{Padding: core.All(3), CornerRadius: 30, BorderWidth: 2, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				if look.Get()%workLooks == i {
					return core.Style{BorderColor: colors.AccentText()}
				}
				return core.Style{BorderColor: core.Transparent}
			}, Children: []core.Node{phone.FaceAvatar{Size: phone.AvatarRow, Face: func() string { return phone.Face(protocol.StudioEmployee{Look: i}) }}}}
	}
	return core.View{TestID: "team-hire-page", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.PhWorkHire(cx) }, back, nil),
		phone.Column("team-hire-form",
			core.Scroll{Behavior: phone.Typing, Horizontal: true, HideIndicator: true, Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, Gap: 4, Padding: core.Symmetric(8, phone.Inset-5)}, Children: faces}}},
			phone.Pad(14, field("studio-name", locales.StudioPersonName, name), field("studio-skill", locales.StudioSkill, skill)),
			core.View{Style: core.Style{Height: core.Pt(18)}},
			phone.Card(cx, "", phone.ActionRow{TestID: "team-hire-room", Icon: lucide.Building, Text: func() string { return locales.PhWorkDepartment(cx) }, Value: func() string { return t.desk.Place(room.Get(), level.Get()) }, Push: true, OnPress: func() { choosing.Set(true) }}),
			core.View{Style: core.Style{Height: core.Pt(18)}},
			phone.Pad(14, field("studio-worker-provider", locales.StudioWorkerProvider, provider), field("studio-worker-model", locales.StudioWorkerModel, model)),
		),
		phone.Dock(cx, phone.Button{TestID: "studio-save-employee", Kind: phone.Primary, Grow: true, Text: func() string { return locales.PhWorkHire(cx) }, Busy: d.Game.Busy.Get, Disabled: off, OnPress: func() {
			at := level.GetUntracked()
			d.Game.Employ(protocol.StudioEmployee{Level: at, Upper: at > 0, Room: room.GetUntracked(), Look: look.GetUntracked(), Name: strings.TrimSpace(name.GetUntracked()), Skill: strings.TrimSpace(skill.GetUntracked()), Provider: strings.TrimSpace(provider.GetUntracked()), Model: strings.TrimSpace(model.GetUntracked())}, func(protocol.StudioEmployee) {
				cx.PlayHaptic(core.HapticSuccess)
				back()
			})
		}}),
		t.desk.RoomSheet(cx, "team-hire-rooms", choosing, func() string { return locales.PhWorkDepartment(cx) }, level, room, nil),
	}}
}
