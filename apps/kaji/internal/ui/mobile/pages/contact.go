package pages

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// workEarlier is how many of somebody's earlier orders their page lists.
const workEarlier = 5

// workContact is the page of who does the work: an employee or a bot, or the sessions of a workspace that belong to nobody of the company.
type workContact struct {
	workTeam
	// emp is the zero one on a workspace's page.
	emp func() companydata.ControlEmployee
	// row is what they do in Control's words, with only its workspace when Control does not list it.
	row func() state.ControlRow
}

// PhoneContact is the page of who does the work: employee id, or the session of the workspace id stands for (state.ContactWorkspace).
func PhoneContact(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio, id string) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		c := workContact{workTeam: workTeam{app: app, desk: s.Control, orders: s.Orders}}
		ws, workspace := state.ContactWorkspace(id)
		c.emp = func() companydata.ControlEmployee { return companydata.ControlEmployee{} }
		if !workspace {
			c.emp = c.keep(cx, func() string { return id })
		}
		var kept state.ControlRow
		c.row = core.NewMemoFunc(cx, func() state.ControlRow {
			// A page on its way out draws what it had.
			if r, ok := c.find(ws, c.emp()); ok {
				kept = r
			}
			return kept
		}, nil).Get
		if core.Untracked(cx, func() bool { return c.row().Workspace.ID == app.SelectedWorkspaceID.Get() }) {
			app.RefreshListeningPorts()
		}
		return c.page(cx)
	})
}

// find is the row of e, or of workspace ws (tracked).
func (c workContact) find(ws string, e companydata.ControlEmployee) (state.ControlRow, bool) {
	if e.ID != "" {
		if r, ok := c.workTeam.row(e); ok {
			return r, true
		}
		for _, a := range c.app.Sessions.Get() {
			if a.ID == e.SessionID && a.ID != "" {
				ws = a.WorkspaceID
			}
		}
		r := state.ControlRow{Workspace: c.workspaceOf(ws), Session: c.session(e.SessionID), Kind: state.AttentionIdle}
		if e.HasMission {
			r.Mission = c.desk.Deps.Find(e.MissionID)
		}
		return r, true
	}
	for _, r := range c.app.Control.Rows.Get() {
		if r.HostID == "" && r.Workspace.ID == ws && ws != "" {
			return r, true
		}
	}
	w := c.workspaceOf(ws)
	r := state.ControlRow{Workspace: w, Kind: state.AttentionIdle}
	if list := c.sessions(ws); len(list) > 0 {
		r.Session = list[0]
	}
	return r, w.ID != ""
}

func (c workContact) workspaceOf(id string) protocol.Workspace {
	for _, w := range c.app.Workspaces.Get() {
		if w.ID == id && id != "" {
			return w
		}
	}
	return protocol.Workspace{}
}

func (c workContact) session(id string) protocol.SessionSnapshot {
	for _, a := range c.app.Sessions.Get() {
		if a.ID == id && id != "" {
			return a
		}
	}
	return protocol.SessionSnapshot{}
}

// sessions are the ones the user can talk to in workspace ws, the latest first (tracked).
func (c workContact) sessions(ws string) []protocol.SessionSnapshot {
	var out []protocol.SessionSnapshot
	for _, a := range c.app.Sessions.Get() {
		if a.WorkspaceID == ws && ws != "" && !a.Archived && a.ParentSessionID == "" {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.SessionSnapshot) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

func (c workContact) person() bool { return c.emp().ID != "" }

// own is the session of whom the page is about (tracked). The row of a mission that somebody leads has the session whose turn it is, which may be another person's.
func (c workContact) own() protocol.SessionSnapshot {
	if c.person() {
		return c.session(c.emp().SessionID)
	}
	return c.row().Session
}

// workspace is where the work is, read outside of a tracked place by what a press does.
func (c workContact) workspace(cx *core.Scope) protocol.Workspace {
	return core.Untracked(cx, c.row).Workspace
}

// bot is the one they are, the zero one for a person or a session (tracked).
func (c workContact) bot() protocol.Bot {
	if b := botNamed(c.app, cmp.Or(c.row().Bot.ID, c.emp().BotID)); b.Name != "" {
		return b
	}
	return protocol.Bot{}
}

func (c workContact) page(cx *core.Scope) core.Node {
	app, colors := c.app, phone.ColorsOf(cx)
	moving, model, mode := core.NewSignal(cx, false), core.NewSignal(cx, false), core.NewSignal(cx, false)
	badge := func() phone.Badge {
		if c.person() {
			return c.line(cx, c.emp()).Badge
		}
		return phone.RowBadge(c.row())
	}
	portrait := core.Show{When: c.person, Then: func(*core.Scope) core.Node {
		return phone.FaceAvatar{Size: phone.AvatarPage, Face: func() string { return orderui.WorkFace(c.emp()) }, Badge: badge}
	}, Else: func(cx *core.Scope) core.Node {
		return phone.RowAvatar(cx, app, c.row, phone.AvatarPage, colors.Background)
	}}
	id := "phone-contact"
	if core.Untracked(cx, c.person) {
		id = "studio-ctrl-staff"
	}
	gap := func(n core.Node) core.Node {
		return core.View{Style: core.Style{Margin: core.Edges{Top: 10}}, Children: []core.Node{n}}
	}
	// Nothing is left to do here or in its conversation once the workspace is archived, and the message that says so can undo it.
	was := core.Untracked(cx, c.row).Workspace
	cx.Effect(func() {
		w := c.row().Workspace
		if w.ID == was.ID && w.Archived && !was.Archived && !c.person() && c.bot().ID == "" {
			cx.Untrack(func() {
				for top := app.Shell.PhoneTop().Page; top == state.PhoneContact || top == state.PhoneThread; top = app.Shell.PhoneTop().Page {
					app.Shell.MobileBack()
				}
			})
		}
		was = w
	})
	return core.View{TestID: id, Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{Back: phone.Back(cx, app), Trailing: core.Show{When: func() bool { return c.row().Workspace.ID != "" || c.bot().ID != "" }, Then: c.menu}},
		phone.Column("phone-contact-body",
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Edges{Left: 2 * phone.Inset, Right: 2 * phone.Inset}}, Children: []core.Node{
				portrait,
				core.Text{TestID: "contact-name", Role: core.RoleHeader, ContentFunc: c.name, MaxLines: 3, Style: phone.TypePerson.Merge(core.Style{FontSize: 24, LineHeight: 30, FontWeight: ui.Bold, TextAlign: core.TextAlignCenter, Margin: core.Edges{Top: 12}}), StyleFunc: theme.Colored(colors.Text)},
				phone.Label(func() string { return c.place(cx) }, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter}), colors.Muted, 2),
			}},
			c.actions(cx),
			core.Show{When: func() bool { return c.row().Mission.Studio != nil || c.row().Workspace.ID != "" }, Then: func(cx *core.Scope) core.Node { return gap(c.current(cx)) }},
			core.Show{When: func() bool { return !c.person() && c.row().Workspace.ID != "" }, Then: func(cx *core.Scope) core.Node { return gap(c.team(cx)) }},
			core.Show{When: func() bool { return c.row().Workspace.ID != "" }, Then: func(cx *core.Scope) core.Node { return gap(c.tools(cx)) }},
			c.settings(cx, moving, model, mode),
			core.Show{When: func() bool { w := c.row().Workspace; return w.ID != "" && !w.Archived }, Then: func(cx *core.Scope) core.Node { return gap(c.organize(cx)) }},
			c.earlier(cx),
			core.View{Style: core.Style{Height: core.Pt(16)}},
		),
		core.Show{When: func() bool { return c.emp().StaffRecord != nil }, Then: func(cx *core.Scope) core.Node { return c.desk.MoveSheet(cx, c.emp, moving) }},
		c.modelSheet(cx, model), c.modeSheet(cx, mode),
	}}
}

func (c workContact) name() string {
	if e := c.emp(); e.ID != "" {
		return e.Name
	}
	return phone.RowName(c.row())
}

// place is what they do in the company and where, or the project and branch of a workspace.
func (c workContact) place(cx *core.Scope) string {
	if e := c.emp(); e.ID != "" {
		parts := []string{e.Role}
		if e.Room != "lounge" {
			at := orderui.TeamPlace(e)
			parts = append(parts, c.desk.Place(at.Room, at.Level))
		}
		return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
	}
	r := c.row()
	provider := r.Session.Provider
	if p := c.app.ProviderByID(provider); p != nil {
		provider = cmp.Or(p.Label, provider)
	}
	return strings.Join(slices.DeleteFunc([]string{provider, phone.RowPlace(c.app, r)}, func(s string) bool { return s == "" }), " · ")
}

// running reports whether there is something to stop (tracked).
func (c workContact) running() bool {
	if e := c.emp(); e.ID != "" {
		return companydata.ControlSectionOf(e) == companydata.SectionWorking || c.row().Kind == state.AttentionWorking && c.own().ID != "" && c.own().ID == c.row().Session.ID
	}
	return botSessionBusy(ref(c.row().Session))
}

func ref[T any](v T) *T { return &v }

// actions are what is done with them most: new work, a search of what was said, putting them off and stopping them, whose mark is a full square.
func (c workContact) actions(cx *core.Scope) core.Node {
	app, colors := c.app, phone.ColorsOf(cx)
	away := func() bool { return !phone.Online(app) }
	face := func(icon phone.Icon, text func() string, tint func() core.Color) core.Node {
		var mark core.Node
		if icon != nil {
			mark = theme.IconOf(icon, 21, tint)
		} else {
			mark = core.View{Style: core.Style{Width: core.Pt(21), Height: core.Pt(21), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(15), Height: core.Pt(15), CornerRadius: 4}, StyleFunc: theme.Filled(tint)}}}
		}
		return core.View{Style: core.Style{Width: core.Pct(100), MinHeight: core.Pt(64), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 3, Padding: core.Symmetric(8, 4)}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
			mark, phone.Label(text, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Medium, TextAlign: core.TextAlignCenter}), tint, 1),
		}}
	}
	cell := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	button := func(id string, icon phone.Icon, label func(*core.Scope) string, tint func() core.Color, off func() bool, press func()) core.Node {
		text := func() string { return label(cx) }
		shade := func() core.Color {
			if off() {
				return colors.Disabled()
			}
			return tint()
		}
		return base.Button{TestID: id, LabelFunc: text, Disabled: off, OnPress: func(core.PressEvent) { press() }, Style: cell, StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(2)}
		}, Children: []core.Node{face(icon, text, shade)}}
	}
	later := core.NewSignal(cx, false)
	has := func() bool { return c.row().Workspace.ID != "" }
	return core.View{Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.Edges{Top: 18, Left: phone.Inset, Right: phone.Inset, Bottom: 6}}, Children: []core.Node{
		button("contact-new-task", lucide.SquarePen, locales.PhWorkNewTask, colors.Text, away, func() {
			cx.Untrack(func() {
				to := state.ComposeTarget{Staff: c.emp().ID, Project: c.row().Workspace.ProjectID}
				if to.Staff == "" {
					to.Provider = c.row().Session.Provider
				}
				app.Shell.OpenCompose(to)
			})
		}),
		core.Show{When: func() bool { return c.own().ID != "" }, Then: func(cx *core.Scope) core.Node {
			return button("contact-find", lucide.Search, locales.PhWorkFindIn, colors.Text, away, func() {
				if app.OpenSession(core.Untracked(cx, c.own).ID) {
					app.Shell.FindInThread.Set(true)
				}
			})
		}},
		core.Show{When: has, Then: func(cx *core.Scope) core.Node {
			text := func() string {
				if at := shellkit.SnoozedLabel(cx, c.row().Workspace); at != "" && c.row().Workspace.IsSnoozed(cx.Now()) {
					return at
				}
				return locales.PhWorkLater(cx)
			}
			return motion.Menu{TestID: "contact-later", Open: later.Get, OnOpenChange: func(o bool, _ base.Reason) { later.Set(o) }, LabelFunc: text, Trigger: ui.Button{Variant: ui.ButtonGhost, Disabled: away, Style: cell.Merge(core.Style{MinHeight: core.Pt(64)})},
				Face: face(lucide.AlarmClock, text, colors.Text), Children: []core.Node{shellkit.SnoozeItems(cx, app, func() protocol.Workspace { return c.row().Workspace }, nil, func() { later.Set(false) })}}
		}},
		core.Show{When: c.running, Then: func(cx *core.Scope) core.Node {
			return button("studio-ctrl-stop", nil, locales.SessionStop, colors.Danger, away, func() {
				cx.Untrack(func() {
					if e := c.emp(); companydata.ControlSectionOf(e) == companydata.SectionWorking {
						c.desk.Stop(e)
					} else {
						cx.PlayHaptic(core.HapticLight)
						app.Bots.StopSession(c.own().ID)
					}
				})
			})
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return c.emp().Resumable() }, Then: func(cx *core.Scope) core.Node {
				return button("studio-ctrl-resume", lucide.Play, locales.BotsResume, colors.Text, func() bool { return away() || c.desk.Deps.Game.Busy.Get() }, func() { c.desk.Control(core.Untracked(cx, c.emp), "resume") })
			}}
		}},
	}}
}

// current is what they work on now: an order with how far it is, or a workspace's conversation.
func (c workContact) current(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	mission := func() protocol.BotItem { return c.row().Mission }
	ordered := func() bool { return mission().Studio != nil }
	done := func() (n, of int) {
		if m := mission().Studio; m != nil {
			for _, t := range m.Tasks {
				if t.Status == "integrated" {
					n++
				}
			}
			of = len(m.Tasks)
		}
		return n, of
	}
	title := func() string {
		if ordered() {
			return mission().Title
		}
		r := c.row()
		return cmp.Or(phone.SpaceWork(r.Workspace, r.Session), r.Workspace.ID)
	}
	progress := func() string {
		if n, of := done(); of > 0 {
			return fmt.Sprintf("%d/%d", n, of)
		}
		return ""
	}
	project := func() string {
		id := c.row().Workspace.ProjectID
		if ordered() {
			id = cmp.Or(mission().Studio.ProjectID, id)
		}
		return phone.ProjectName(c.app, id)
	}
	branch := func() string { return checkoutOf(c.row().Workspace).Branch }
	id := "phone-contact-chat"
	if core.Untracked(cx, ordered) {
		id = "studio-ctrl-open-order"
	}
	reason := func() string {
		if r := c.row(); r.Kind == state.AttentionFailed {
			return strings.TrimSpace(cmp.Or(state.ErrorText(cx, r.Session.LastError), r.Mission.WaitReason))
		}
		return ""
	}
	return base.Button{TestID: id, LabelFunc: func() string { return title() + ", " + progress() }, OnPress: func(core.PressEvent) {
		cx.Untrack(func() {
			if ordered() {
				c.app.Shell.OpenStudioOrder(mission().ID)
			} else {
				c.app.Control.Open(c.row())
			}
		})
	}, Style: core.Style{Margin: core.Symmetric(0, phone.Inset), Padding: core.Symmetric(13, phone.Inset), Gap: 3}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: func() core.Style {
		return core.Style{Background: colors.Surface(), Active: &core.Style{Background: colors.Surface3()}, FocusVisible: ui.FocusRing(2)}
	}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			phone.Label(title, phone.TypeName.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 2),
			phone.Label(progress, phone.TypeBody, colors.Faint, 1), phone.Push(cx),
		}},
		core.Show{When: func() bool { return project() != "" || branch() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14}, Children: []core.Node{
				phone.Label(project, phone.TypeBody, colors.Muted, 1), phone.Label(branch, phone.TypeMono.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 1),
			}}
		}},
		core.Show{When: func() bool { return reason() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(reason, phone.TypeBody, colors.Danger, 4) }},
		core.Show{When: func() bool { return progress() != "" }, Then: func(cx *core.Scope) core.Node {
			parts := func() []int {
				n, of := done()
				out := make([]int, of)
				for i := range out {
					if i < n {
						out[i] = 1
					}
				}
				return out
			}
			return core.View{Style: core.Style{Direction: core.Row, Gap: 4, Margin: core.Edges{Top: 9, Bottom: 2}}, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				var kids []core.Node
				for _, on := range parts() {
					tint := colors.Surface3
					if on == 1 {
						tint = colors.Up
					}
					kids = append(kids, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Height: core.Pt(4), CornerRadius: 2}, StyleFunc: theme.Filled(tint)})
				}
				return core.Group(kids)
			})}}
		}},
	}}
}

// team are the sessions of a workspace, and a new one.
func (c workContact) team(cx *core.Scope) core.Node {
	app, colors := c.app, phone.ColorsOf(cx)
	list := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot { return c.sessions(c.row().Workspace.ID) }, nil).Get
	return phone.Card(cx, "contact-sessions",
		core.EachFunc(list, func(a protocol.SessionSnapshot) string { return a.ID }, screens.EqualSessionSnapshot, func(cx *core.Scope, a func() protocol.SessionSnapshot, _ func() int) core.Node {
			id := a().ID
			return phone.ActionRow{TestID: "contact-session-" + id, Leading: core.Dynamic(func(cx *core.Scope) core.Node {
				return theme.Icon(theme.ProviderIcon(cx, a().Provider, app.ProviderExtends(a().Provider)), 21, colors.Text)
			}), Text: func() string { return cmp.Or(a().Title, a().Provider) }, Value: func() string { return screens.BotSessionStatusLabel(cx, a().Status) }, Push: true, OnPress: func() { app.OpenSession(id) }}
		}),
		phone.ActionRow{TestID: "contact-new-session", Icon: lucide.Plus, Text: func() string { return locales.PhWorkNewSession(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
			app.SelectWorkspace(c.workspace(cx).ID)
			app.StartNewSessionDraft()
		}},
	)
}

func checkoutOf(w protocol.Workspace) protocol.CheckoutStatus {
	if w.CheckoutStatus == nil {
		return protocol.CheckoutStatus{}
	}
	return *w.CheckoutStatus
}

// tools lead to the workspace's own pages.
func (c workContact) tools(cx *core.Scope) core.Node {
	app, colors := c.app, phone.ColorsOf(cx)
	status := func() protocol.CheckoutStatus { return checkoutOf(c.row().Workspace) }
	here := func() bool { return app.SelectedWorkspaceID.Get() == c.row().Workspace.ID }
	row := func(kind state.PaneKind, icon phone.Icon, text func(*core.Scope) string, value func() string) phone.ActionRow {
		return phone.ActionRow{TestID: "contact-pane-" + string(kind), Icon: icon, Text: func() string { return text(cx) }, Value: value, Push: true, OnPress: func() { app.OpenWorkspacePane(c.workspace(cx).ID, kind) }}
	}
	pane := func(kind state.PaneKind) phone.ActionRow {
		icon, label := shellkit.PaneMeta(cx, kind)
		return row(kind, icon, func(*core.Scope) string { return label() }, nil)
	}
	terminals := func() string {
		n := 0
		for _, t := range app.Terminals.Get() {
			if t.WorkspaceID == c.row().Workspace.ID {
				n++
			}
		}
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	changes := row(state.PaneDiff, lucide.FileDiff, locales.PhWorkChanges, nil)
	changes.End = core.Show{When: func() bool { return status().Additions+status().Deletions > 0 }, Then: func(*core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, FlexShrink: core.NoShrink}, Children: []core.Node{
			phone.Label(func() string { return "+" + strconv.Itoa(status().Additions) }, phone.TypeMono, colors.AddText, 1),
			phone.Label(func() string { return "−" + strconv.Itoa(status().Deletions) }, phone.TypeMono, colors.DelText, 1),
		}}
	}}
	return phone.Card(cx, "contact-tools", changes,
		row(state.PaneGit, lucide.GitPullRequest, locales.PhWorkCommits, func() string {
			switch st := status(); {
			case st.PullRequest != nil && st.PullRequest.Number > 0:
				return "#" + strconv.Itoa(st.PullRequest.Number)
			case st.Dirty:
				return locales.PhWorkUncommitted(cx)
			case st.Ahead > 0:
				return locales.PhWorkUnpushed(cx)
			}
			return ""
		}),
		row(state.PaneTerminal, lucide.Terminal, locales.PaneTerminal, terminals),
		row(state.PaneEditor, lucide.Folder, locales.PaneFiles, nil),
		row(state.PaneBrowser, lucide.Globe, locales.PaneBrowser, func() string {
			if !here() {
				return ""
			}
			return state.BrowserURLLabel(app.BrowserURL.Get())
		}),
		pane(state.PaneScripts), pane(state.PaneDesign),
		core.Show{When: app.DeployAllowed, Then: func(*core.Scope) core.Node { return pane(state.PaneDeploy) }},
	)
}

// settings are how they work: the model, what it may do, how full its memory is, what they remember and where they sit.
func (c workContact) settings(cx *core.Scope, moving, model, mode *core.Signal[bool]) core.Node {
	app := c.app
	session := c.own
	away := func() bool { return !phone.Online(app) }
	text := func(label func(*core.Scope) string) func() string { return func() string { return label(cx) } }
	tab := func(t state.BotTab) func() {
		return func() {
			cx.Untrack(func() {
				app.Bots.SelectBot(c.bot().ID)
				app.Bots.ActiveTab.Set(t)
			})
		}
	}
	return core.Show{When: func() bool { return session().ID != "" || c.bot().ID != "" || c.emp().StaffRecord != nil }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Margin: core.Edges{Top: 10}}, Children: []core.Node{phone.Card(cx, "contact-settings",
			core.Show{When: func() bool { return session().ID != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "contact-model", Icon: lucide.Cpu, Text: text(locales.PhWorkModel), Value: func() string { return modelLine(cx, app, session()) }, Push: true, Disabled: away, OnPress: func() { model.Set(true) }}
			}},
			core.Show{When: func() bool { return len(modesOf(app, session())) > 0 }, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "contact-permissions", Icon: lucide.ShieldCheck, Text: text(locales.PhWorkPermissions), Value: func() string {
					for _, m := range modesOf(app, session()) {
						if m.ID == session().Mode {
							return m.Label
						}
					}
					return session().Mode
				}, Push: true, Disabled: away, OnPress: func() { mode.Set(true) }}
			}},
			core.Show{When: func() bool { u := session().Usage; return u != nil && u.ContextWindowMaxTokens > 0 }, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "contact-context", Icon: lucide.Gauge, Text: text(locales.PhWorkContext), Value: func() string {
					if u := session().Usage; u != nil && u.ContextWindowMaxTokens > 0 {
						return strconv.Itoa(int(100*int64(u.ContextWindowUsed)/int64(u.ContextWindowMaxTokens))) + "%"
					}
					return ""
				}, Push: true, OnPress: func() {
					app.SelectSession(core.Untracked(cx, session).ID)
					app.ContextWindowOpen.Set(true)
				}}
			}},
			core.Show{When: func() bool { return c.bot().ID != "" }, Then: func(cx *core.Scope) core.Node {
				return core.Group{phone.Actions(cx,
					phone.ActionRow{TestID: "contact-items", Icon: lucide.ListTodo, Text: text(locales.BotsTabItems), Value: func() string {
						if n := c.bot().NeedsYouCount; n > 0 {
							return strconv.Itoa(n)
						}
						return ""
					}, Push: true, OnPress: tab(state.BotTabItems)},
					phone.ActionRow{TestID: "contact-memory", Icon: lucide.Brain, Text: text(locales.PhWorkMemory), Push: true, OnPress: tab(state.BotTabMemory)},
					phone.ActionRow{TestID: "contact-access", Icon: lucide.KeyRound, Text: text(locales.BotsTabAccessShort), Push: true, OnPress: tab(state.BotTabAccess)},
				)}
			}},
			core.Show{When: func() bool { return c.emp().StaffRecord != nil }, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "studio-ctrl-move", Icon: lucide.Building, Text: text(locales.PhWorkDepartment), Value: func() string { at := orderui.TeamPlace(c.emp()); return c.desk.Place(at.Room, at.Level) }, Push: true, Disabled: func() bool { return away() || c.desk.Deps.Game.Busy.Get() }, OnPress: func() {
					at := orderui.TeamPlace(core.Untracked(cx, c.emp))
					c.desk.MoveLevel.Set(at.Level)
					c.desk.MoveRoom.Set(at.Room)
					moving.Set(true)
				}}
			}},
		)}}
	}}
}

// earlier are the orders they finished, the latest first.
func (c workContact) earlier(cx *core.Scope) core.Node {
	list := core.NewMemoFunc(cx, func() []protocol.BotItem {
		id := c.emp().ID
		if id == "" {
			return nil
		}
		current := c.row().Mission.ID
		out := slices.DeleteFunc(slices.Clone(companydata.OfficeItems(c.orders.Items(), "")), func(it protocol.BotItem) bool {
			if it.ID == current || it.Status != protocol.BotItemClosed {
				return true
			}
			for seat := 0; seat <= len(it.Studio.Hires); seat++ {
				if it.StudioEmployeeID(seat) == id {
					return false
				}
			}
			return true
		})
		slices.SortStableFunc(out, func(a, b protocol.BotItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
		return out[:min(len(out), workEarlier)]
	}, nil).Get
	return core.Show{When: func() bool { return len(list()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Group{
			phone.CardTitle(cx, func() string { return locales.PhWorkEarlier(cx) }),
			phone.Card(cx, "contact-earlier", core.EachFunc(list, func(it protocol.BotItem) string { return it.ID }, screens.EqualBotItem, func(cx *core.Scope, it func() protocol.BotItem, _ func() int) core.Node {
				id := it().ID
				return phone.ActionRow{TestID: "contact-order-" + id, Icon: lucide.ClipboardList, Text: func() string { return it().Title }, Value: func() string { return it().UpdatedAt.Local().Format("01/02") }, Push: true, OnPress: func() { c.app.Shell.OpenStudioOrder(id) }}
			})),
		}
	}}
}

// modelLine names a's model and how hard it thinks (tracked).
func modelLine(cx *core.Scope, app *state.AppState, a protocol.SessionSnapshot) string {
	m := modelOf(app, a)
	name := cmp.Or(m.Label, a.Model, locales.ComposerModelDefault(cx))
	for _, o := range m.ThinkingOptions {
		if o.ID == a.ThinkingOption {
			return name + " " + o.Label
		}
	}
	return name
}

func modelsOf(app *state.AppState, a protocol.SessionSnapshot) []protocol.AgentModelDefinition {
	if p := app.ProviderByID(a.Provider); p != nil {
		return p.Models
	}
	return nil
}

func modelOf(app *state.AppState, a protocol.SessionSnapshot) protocol.AgentModelDefinition {
	for _, m := range modelsOf(app, a) {
		if m.ID == a.Model || a.Model == "" && m.IsDefault || slices.Contains(m.Aliases, a.Model) {
			return m
		}
	}
	return protocol.AgentModelDefinition{}
}

func modesOf(app *state.AppState, a protocol.SessionSnapshot) []protocol.SessionMode {
	if p := app.ProviderByID(a.Provider); p != nil && a.ID != "" {
		return p.Modes
	}
	return nil
}

// change sends what of the session changes, through the composer when it shows the same session, so that both agree.
func (c workContact) change(cx *core.Scope, req protocol.UpdateSessionRequest, composer func()) {
	cx.PlayHaptic(core.HapticSelection)
	if req.SessionID = core.Untracked(cx, c.own).ID; req.SessionID == c.app.SelectedSessionID.GetUntracked() {
		composer()
		return
	}
	c.app.UpdateActiveSession(req)
}

func (c workContact) modelSheet(cx *core.Scope, open *core.Signal[bool]) core.Node {
	app := c.app
	session := c.own
	shut := func() { open.Set(false) }
	return phone.Sheet{TestID: "contact-model-sheet", Open: open.Get, OnClose: shut, Title: func() string { return locales.PhWorkModel(cx) }, Children: []core.Node{
		core.Each(func() []protocol.AgentModelDefinition { return modelsOf(app, session()) }, func(m protocol.AgentModelDefinition) string { return m.ID }, func(cx *core.Scope, m func() protocol.AgentModelDefinition, i func() int) core.Node {
			id := m().ID
			return phone.ActionRow{TestID: "contact-model-" + strconv.Itoa(i()), Text: func() string { return cmp.Or(m().Label, id) }, Checked: func() bool { return modelOf(app, session()).ID == id }, OnPress: func() {
				c.change(cx, protocol.UpdateSessionRequest{Model: id}, func() { app.SelectComposerModel(id) })
				shut()
			}}
		}),
		core.Show{When: func() bool { return len(modelOf(app, session()).ThinkingOptions) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.SectionHeader(cx, func() string { return locales.ComposerThinking(cx) }, nil),
				core.Each(func() []protocol.AgentSelectOption { return modelOf(app, session()).ThinkingOptions }, func(o protocol.AgentSelectOption) string { return o.ID }, func(cx *core.Scope, o func() protocol.AgentSelectOption, i func() int) core.Node {
					id := o().ID
					return phone.ActionRow{TestID: "contact-thinking-" + strconv.Itoa(i()), Text: func() string { return cmp.Or(o().Label, id) }, Checked: func() bool { return session().ThinkingOption == id }, OnPress: func() {
						c.change(cx, protocol.UpdateSessionRequest{ThinkingOption: id}, func() { app.SelectComposerThinking(id) })
						shut()
					}}
				}),
			}
		}},
	}}
}

func (c workContact) modeSheet(cx *core.Scope, open *core.Signal[bool]) core.Node {
	app := c.app
	session := c.own
	shut := func() { open.Set(false) }
	return phone.Sheet{TestID: "contact-mode-sheet", Open: open.Get, OnClose: shut, Title: func() string { return locales.PhWorkPermissions(cx) }, Children: []core.Node{
		core.Show{When: func() bool { return session().SideChatOf != "" }, Then: func(cx *core.Scope) core.Node {
			allow := func() string { return locales.SideChatAllowChanges(cx) }
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(3, phone.Inset)}, Children: []core.Node{
				phone.Label(allow, phone.TypeLabel.Merge(phone.Grow), phone.ColorsOf(cx).Text, 2),
				phone.Switch{TestID: "side-chat-allow-changes", Label: allow, Checked: func() bool { return !session().ReadOnly }, OnChange: func(on bool) { app.AllowSideChatChanges(core.Untracked(cx, session).ID, on) }},
			}}
		}},
		core.Each(func() []protocol.SessionMode { return modesOf(app, session()) }, func(m protocol.SessionMode) string { return m.ID }, func(cx *core.Scope, m func() protocol.SessionMode, i func() int) core.Node {
			id := m().ID
			return phone.ActionRow{TestID: "contact-mode-" + strconv.Itoa(i()), Text: func() string { return cmp.Or(m().Label, id) }, Checked: func() bool { return session().Mode == id }, OnPress: func() {
				c.change(cx, protocol.UpdateSessionRequest{Mode: id}, func() { app.SelectComposerMode(id) })
				shut()
			}}
		}),
	}}
}

// menu is what is done less often: with the workspace, with its conversation, and with a bot.
func (c workContact) menu(cx *core.Scope) core.Node {
	app, sh := c.app, c.app.Shell
	ws := func() protocol.Workspace { return c.row().Workspace }
	has := func() bool { return ws().ID != "" }
	open := func() bool { return has() && !ws().Archived }
	return prefsui.PhoneMenu(cx, "contact-more", lucide.Ellipsis, func() string { return locales.WorkspaceHeaderMore(cx) }, func(closeThen func(func()) func()) []core.Node {
		item := func(id string, icon phone.Icon, text func() string, run func(protocol.Workspace)) core.Node {
			return motion.MenuItem{TestID: "contact-" + id, Icon: icon, TextFunc: text, OnSelect: closeThen(func() { run(c.workspace(cx)) })}
		}
		say := func(label func(*core.Scope) string) func() string { return func() string { return label(cx) } }
		// These act on the conversation the app has open.
		talk := func(run func()) func(protocol.Workspace) {
			return func(protocol.Workspace) {
				if app.OpenSession(core.Untracked(cx, c.own).ID) {
					run()
				}
			}
		}
		return []core.Node{
			core.Show{When: open, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					item("rename", lucide.Pencil, say(locales.ShellRename), func(w protocol.Workspace) { app.RenameWorkspaceID.Set(w.ID) }),
					item("pin", lucide.Pin, func() string {
						if ws().Pinned {
							return locales.ActionUnpin(cx)
						}
						return locales.ActionPin(cx)
					}, func(w protocol.Workspace) { sh.TogglePin(w.ID) }),
					motion.MenuItem{TestID: "contact-done", Icon: lucide.Check, TextFunc: func() string {
						if sh.IsCompleted(ws().ID) {
							return locales.DiffNoteReopen(cx)
						}
						return locales.InboxMarkDone(cx)
					}, Disabled: func() bool { return !sh.IsCompleted(ws().ID) && !sh.CanComplete(ws().ID) }, OnSelect: closeThen(func() {
						if id := c.workspace(cx).ID; core.Untracked(cx, func() bool { return sh.IsCompleted(id) }) {
							sh.ReopenTask(id)
						} else {
							sh.DoneWorkspace(id)
						}
					})},
					item("title", lucide.Sparkles, say(locales.TitleRegenerate), func(w protocol.Workspace) { app.Titles.RegenerateWorkspace(w.ID) }),
					ui.MenuSeparator{},
				}
			}},
			core.Show{When: func() bool { return c.own().ID != "" }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					item("search-chats", lucide.TextSearch, say(locales.SearchChatsTitle), func(protocol.Workspace) { app.ChatSearchOpen.Set(true) }),
					core.Show{When: app.SessionFiles.Available, Then: func(*core.Scope) core.Node {
						return item("files", lucide.Files, say(locales.SessionFilesTitle), talk(func() { app.SessionFiles.Open(core.Untracked(cx, c.own).ID) }))
					}},
					item("export", lucide.Download, say(locales.ChatExportMarkdown), talk(app.CopyActiveConversation)),
					item("copy-link", lucide.Link, say(locales.ComposerCopySessionLink), func(protocol.Workspace) { app.CopySessionLink(core.Untracked(cx, c.own).ID) }),
				}
			}},
			core.Show{When: open, Then: func(cx *core.Scope) core.Node {
				source := func(id string, icon phone.Icon, text func() string) core.Node {
					return item("tasks-"+id, icon, text, func(w protocol.Workspace) {
						app.SelectWorkspace(w.ID)
						app.OpenTaskDrawer(id)
					})
				}
				return core.Group{
					item("import-session", lucide.ClockFading, say(locales.PhWorkImport), func(w protocol.Workspace) {
						app.ImportSessionInto.Set(w.ID)
						app.ImportSessionOpen.Set(true)
					}),
					motion.Submenu{TestID: "contact-tasks", Text: locales.WorkspaceTasks(cx), Icon: lucide.ListTodo, Back: locales.ShellBack(cx), Children: []core.Node{
						source(state.TaskSourceForge, lucide.CircleDot, say(locales.GitIssuesTitle)),
						source(state.TaskSourceLinear, lucide.ListTodo, func() string { return "Linear" }),
						source(state.TaskSourceJira, lucide.ListTodo, func() string { return "Jira" }),
					}},
					c.ports(cx),
					item("cleanup", lucide.BrushCleaning, say(locales.PhWorkCleanup), func(protocol.Workspace) { prefsui.OpenSettingsPage(app, state.SettingsWorktrees) }),
					ui.MenuSeparator{},
					item("archive", lucide.Archive, say(locales.ShellArchiveWorkspace), func(w protocol.Workspace) { sh.ConfirmArchiveWorkspace(w, false) }),
				}
			}},
		}
	})
}

// ports are what listens for the workspace, each opening in its browser.
func (c workContact) ports(cx *core.Scope) core.Node {
	app := c.app
	list := func() []protocol.ListeningPort {
		if ws := c.row().Workspace.ID; ws != app.SelectedWorkspaceID.Get() {
			return nil
		}
		return app.ListeningPorts.Get()
	}
	return core.Show{When: func() bool { return len(list()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return motion.Submenu{TestID: "contact-ports", Text: locales.ExplorerPorts(cx), Icon: lucide.EthernetPort, Back: locales.ShellBack(cx), Children: []core.Node{
			core.Each(list, func(p protocol.ListeningPort) string { return fmt.Sprintf("%d:%d", p.Port, p.PID) }, func(cx *core.Scope, p func() protocol.ListeningPort, _ func() int) core.Node {
				return motion.MenuItem{TestID: fmt.Sprintf("contact-port-%d", p().Port), TextFunc: func() string { return fmt.Sprintf(":%d %s", p().Port, p().Process) }, OnSelect: func() { app.OpenURLInBrowser(p().URL) }}
			}),
		}}
	}}
}
