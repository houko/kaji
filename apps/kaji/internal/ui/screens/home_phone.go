package screens

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// answerHold is how long an answered row keeps its place before it folds away.
	answerHold = 1500 * time.Millisecond
	// movedGuard is how long the answers of a row that has just moved ignore a tap, which was meant for what was there before.
	movedGuard = 400 * time.Millisecond
	// roomyRows is how many rows a page holds with room for a second line of detail.
	roomyRows = 6
)

// PhoneHome is Home in the compact layout: the workspaces that wait, finished, failed, work or sleep, as rows that answer in place.
func PhoneHome(cx *core.Scope, app *state.AppState) core.Node {
	any := func() bool {
		return len(app.Projects.Get()) > 0 || len(app.Workspaces.Get()) > 0 || homeMultiHost(app)
	}
	return core.View{TestID: "home-surface", Style: phone.Fill, Children: []core.Node{
		phone.TabHeader(cx, app, func() string { return locales.NavHome(cx) }, phoneHostFilter(cx, app), phoneHomeTools(cx, app)),
		core.Show{When: any, Then: func(cx *core.Scope) core.Node { return newPhoneHomeList(cx, app).render() }, Else: func(cx *core.Scope) core.Node {
			// Without a connection an empty list says nothing about the computer.
			return core.Show{When: func() bool { return phone.Online(app) }, Then: func(cx *core.Scope) core.Node { return phoneHomeEmpty(cx, app) }, Else: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
		}},
	}}
}

// phoneHomeTools opens a pane beside the workspaces: Design, then the panes the desktop's Tools list.
func phoneHomeTools(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	item := func(id string, k state.PaneKind) core.Node {
		icon, label := shellkit.PaneMeta(cx, k)
		return motion.MenuItem{TestID: id, TextFunc: label, Icon: icon, OnSelect: func() { open.Set(false); app.OpenPane(k) }}
	}
	items := []core.Node{item("home-design", state.PaneDesign)}
	for _, k := range shellkit.WorkspacePanes {
		if k != state.PaneDesign {
			items = append(items, item("home-pane-"+string(k), k))
		}
	}
	return motion.Menu{TestID: "home-tools", Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, LabelFunc: func() string { return locales.WorkspaceTools(cx) },
		Face: phone.MenuIcon(cx, lucide.LayoutGrid, 22, phone.Target), Children: items}
}

// phoneHostFilter narrows Home to one of several computers.
func phoneHostFilter(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	open := core.NewSignal(cx, false)
	options := func() []homeHostOption {
		out := []homeHostOption{{name: locales.HomeAllHosts(cx)}, {id: app.ActiveHostID.Get(), name: app.ActiveHostName()}}
		for _, rh := range app.RemoteHosts() {
			out = append(out, homeHostOption{id: rh.ID, name: rh.Name})
		}
		return out
	}
	current := func() string {
		for _, o := range options() {
			if o.id == h.HostScope() {
				return o.name
			}
		}
		return ""
	}
	return core.Show{When: func() bool { return homeMultiHost(app) }, Then: func(cx *core.Scope) core.Node {
		return core.Group{
			phone.ScopeButton(cx, "home-hosts", func() string { return locales.HomeHostFilter(cx) + ", " + current() }, current, func() { open.Set(true) }),
			phone.Sheet{TestID: "home-hosts-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.HomeHostFilter(cx) }, Children: []core.Node{
				core.View{Children: []core.Node{core.Each(options, func(o homeHostOption) string { return o.id }, func(cx *core.Scope, item func() homeHostOption, _ func() int) core.Node {
					id := item().id
					icon := lucide.Monitor
					if id == "" {
						icon = lucide.Layers
					}
					return core.Group{phone.ActionRow{TestID: "home-hosts-" + nonEmptyStr(id, "all"), Icon: icon, Text: func() string { return item().name }, Checked: func() bool { return h.HostScope() == id }, OnPress: func() {
						open.Set(false)
						_ = h.HostFilter.Set(id)
					}}, phone.Hairline(cx, 51)}
				})}},
			}},
		}
	}}
}

// phoneHomeEmpty is Home before the computer's first project, with the two ways to start.
func phoneHomeEmpty(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{TestID: "home-empty", Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(24, 32)}), Children: []core.Node{
		theme.Icon(lucide.FolderPlus, 40, colors.Faint),
		phone.Label(func() string { return locales.WelcomeTitle(cx) }, phone.TypeNavTitle.Merge(core.Style{TextAlign: core.TextAlignCenter, Margin: core.Edges{Top: 16}}), colors.Text, 2),
		phone.Label(func() string { return locales.WelcomeSubtitle(cx) }, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(320), Margin: core.Edges{Top: 6}}), colors.Muted, 0),
		core.View{Style: core.Style{Gap: 8, Width: core.Pct(100), MaxWidth: core.Pt(280), Margin: core.Edges{Top: 24}}, Children: []core.Node{
			phone.Button{TestID: "welcome-open-project", Kind: phone.Primary, Text: func() string { return locales.ShellAddProject(cx) }, OnPress: func() { app.NewWorkspaceOpen.Set(true) }},
			phone.Button{TestID: "welcome-start-demo", Text: func() string { return locales.HomeTryDemo(cx) }, OnPress: func() { app.CreateDemoWorkspace() }},
		}},
	}}
}

// --- List ---

// heldRow is a row the user has just answered, as it was: it stays where it is, saying what the answer was, until answerHold is over and no finger is down.
type heldRow struct {
	row     state.HomeRow
	section string
	at      int
	outcome string
	due     bool
}

// phoneHomeList is Home's list. Its order holds while a finger is down or the page is scrolled, and answered rows leave after their outcome has shown.
type phoneHomeList struct {
	cx  *core.Scope
	app *state.AppState
	// held are the answered rows, and folded the answered ones that left while the order holds, which would otherwise show them where they were.
	held   *core.Signal[[]heldRow]
	folded *core.Signal[[]string]
	// sections are HomeState.Sections with the held rows in place.
	sections *core.Memo[[]state.HomeSectionView]
	finger   bool
	scrolled *core.Signal[bool]
	// order and moved tell when a row's place last changed.
	order   []string
	moved   map[string]time.Time
	focused *core.Signal[bool]
	touch   bool
	scroll  *core.Ref
}

func newPhoneHomeList(cx *core.Scope, app *state.AppState) *phoneHomeList {
	p := &phoneHomeList{cx: cx, app: app, held: core.NewSignalFunc(cx, []heldRow(nil), nil), folded: core.NewSignalFunc(cx, []string(nil), nil), scrolled: core.NewSignal(cx, false),
		moved: map[string]time.Time{}, focused: core.NewSignal(cx, false), touch: cx.Env().Idiom() == core.IdiomPhone, scroll: &core.Ref{}}
	h := app.Home
	p.sections = core.NewMemoFunc(cx, func() []state.HomeSectionView { return placeHeld(h.Sections.Get(), p.held.Get(), p.folded.Get()) }, nil)
	cx.Effect(func() {
		var order []string
		for _, sec := range p.sections.Get() {
			for _, r := range sec.Rows {
				order = append(order, r.Key)
			}
		}
		for i, key := range order {
			if was := slices.Index(p.order, key); was >= 0 && was != i {
				p.moved[key] = time.Now()
			}
		}
		p.order = order
	})
	cx.Cleanup(func() { h.Freeze(state.FreezePointer|state.FreezeFocus|state.FreezeModifier, false) })
	return p
}

// placeHeld puts the held rows back where they were answered and leaves the folded ones out.
func placeHeld(sections []state.HomeSectionView, held []heldRow, folded []string) []state.HomeSectionView {
	if len(held) == 0 && len(folded) == 0 {
		return sections
	}
	out := make([]state.HomeSectionView, 0, len(sections))
	for _, sec := range sections {
		sec.Rows = slices.DeleteFunc(slices.Clone(sec.Rows), func(r state.HomeRow) bool {
			return slices.ContainsFunc(held, func(a heldRow) bool { return a.row.Key == r.Key }) || (sec.Key == state.HomeNeedsYou && !r.HasCard && slices.Contains(folded, r.Key))
		})
		for _, a := range held {
			if a.section == sec.Key {
				sec.Rows = slices.Insert(sec.Rows, min(a.at, len(sec.Rows)), a.row)
			}
		}
		out = append(out, sec)
	}
	return out
}

// outcome is what the user answered row key with while it is held, else "" (tracked).
func (p *phoneHomeList) outcome(key string) string {
	for _, a := range p.held.Get() {
		if a.row.Key == key {
			return a.outcome
		}
	}
	return ""
}

// answer runs act, which answers row r, and holds the row in place with its outcome. A tap on a row that has just moved does nothing.
func (p *phoneHomeList) answer(r state.HomeRow, outcome string, act func() bool) {
	if time.Since(p.moved[r.Key]) < movedGuard {
		return
	}
	a := heldRow{row: r, section: r.Section, outcome: outcome}
	for _, sec := range p.sections.GetUntracked() {
		if sec.Key == r.Section {
			a.at = max(0, slices.IndexFunc(sec.Rows, func(o state.HomeRow) bool { return o.Key == r.Key }))
		}
	}
	if !act() {
		p.cx.PlayHaptic(core.HapticWarning)
		return
	}
	p.cx.PlayHaptic(core.HapticLight)
	if outcome == "" {
		return
	}
	p.held.Update(func(list []heldRow) []heldRow { return append(slices.Clone(list), a) })
	p.cx.AfterFunc(answerHold, func() {
		p.held.Update(func(list []heldRow) []heldRow {
			list = slices.Clone(list)
			for i := range list {
				if list[i].row.Key == r.Key {
					list[i].due = true
				}
			}
			return list
		})
		p.release()
	})
}

// release folds the answered rows whose time is over, unless a finger is on the list.
func (p *phoneHomeList) release() {
	if p.finger {
		return
	}
	var keep []heldRow
	var gone []string
	for _, a := range p.held.GetUntracked() {
		if a.due {
			gone = append(gone, a.row.Key)
		} else {
			keep = append(keep, a)
		}
	}
	if len(gone) == 0 {
		return
	}
	p.reflow()
	p.held.Set(keep)
	if p.scrolled.GetUntracked() {
		p.folded.Update(func(cur []string) []string { return append(slices.Clone(cur), gone...) })
	}
}

func (p *phoneHomeList) reflow() {
	if !core.Untracked(p.cx, p.cx.Env().ReduceMotion) {
		p.cx.AnimateLayout(core.LayoutAnimation{Update: &core.LayoutTransition{Curve: core.LayoutEaseOut, Duration: 200 * time.Millisecond}})
	}
}

// resort lets the list take its own order again.
func (p *phoneHomeList) resort() {
	p.reflow()
	p.app.Home.Freeze(state.FreezePointer|state.FreezeFocus|state.FreezeModifier, false)
	p.folded.Set(nil)
}

func (p *phoneHomeList) render() core.Node {
	cx, app, h := p.cx, p.app, p.app.Home
	colors := phone.ColorsOf(cx)
	ref := &core.Ref{}
	cx.Effect(func() {
		if h.FocusList.Get() {
			cx.Untrack(func() {
				h.FocusList.Set(false)
				if !p.touch {
					cx.Post(ref.Focus)
				}
			})
		}
	})
	refreshing := core.NewSignal(cx, false)
	rows := func() int {
		n := 0
		for _, sec := range p.sections.Get() {
			n += len(sec.Rows)
		}
		return n
	}
	roomy := core.NewMemo(cx, func() bool { return rows() <= roomyRows })
	list := phone.Column("home-scroll",
		core.Show{When: func() bool { return h.Filter.Get() != "" }, Then: func(cx *core.Scope) core.Node { return phoneHomeFilter(cx, h) }},
		phoneDispatchRows(cx, app),
		core.View{Children: []core.Node{core.Each(p.sections.Get, func(s state.HomeSectionView) string { return s.Key }, func(cx *core.Scope, sec func() state.HomeSectionView, index func() int) core.Node {
			return p.section(cx, sec, index, roomy.Get)
		})}},
		core.Show{When: func() bool { return rows() == 0 && len(h.Dispatches()) == 0 && h.Filter.Get() == "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{AlignItems: core.AlignStart, Padding: core.Edges{Left: phone.TextEdge - 8}}, Children: []core.Node{
				phone.TextAction(cx, "home-new", func() string { return locales.NewWorkspace(cx) }, func() { app.Shell.ComposeOpen.Set(true) }),
			}}
		}},
	)
	list.Ref, list.ScrollEventThrottle = p.scroll, 50*time.Millisecond
	list.OnScroll = func(e core.ScrollEvent) {
		on := e.Offset.Y > 8
		if on == p.scrolled.GetUntracked() {
			return
		}
		p.scrolled.Set(on)
		if on {
			h.Freeze(state.FreezeModifier, true)
			return
		}
		h.Freeze(state.FreezeModifier, false)
		p.folded.Set(nil)
	}
	list.Refreshing = refreshing.Get
	list.OnRefresh = func() {
		refreshing.Set(true)
		p.resort()
		app.RefreshAll()
		cx.AfterFunc(700*time.Millisecond, func() { refreshing.Set(false) })
	}
	page := core.View{TestID: "home-list", Ref: ref, Style: phone.Fill, LabelFunc: func() string { return locales.NavHome(cx) },
		OnTouch: func(e core.TouchEvent) {
			p.finger = e.Phase == core.TouchStart || e.Phase == core.TouchMove
			h.Freeze(state.FreezePointer, p.finger)
			p.release()
		},
		Children: []core.Node{
			list,
			core.Show{When: func() bool { return (p.scrolled.Get() || !p.touch) && h.PendingWhileFrozen() > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(8), Left: core.Pt(0), Right: core.Pt(0), AlignItems: core.AlignCenter}, PointerEvents: core.PointerEventsBoxNone, Children: []core.Node{
					phone.Button{TestID: "home-show-new", Icon: lucide.ArrowUp, Text: func() string { return locales.HomeNewWhileFrozen(cx, h.PendingWhileFrozen()) }, OnPress: func() {
						p.resort()
						p.scroll.ScrollTo(core.Point{}, true)
					}},
				}}
			}},
		},
	}
	if !p.touch {
		// A narrow desktop window has a pointer and keys, which walk and decide the rows as they do on the wide layout.
		page.Focusable = func() bool { return true }
		page.OnFocusIn = func() { p.focused.Set(true); h.Freeze(state.FreezeFocus, true) }
		page.OnFocusOut = func() { p.focused.Set(false); h.Freeze(state.FreezeFocus, false) }
		page.OnMouseEnter = func(core.MouseEvent) { h.Freeze(state.FreezePointer, true) }
		page.OnMouseLeave = func(core.MouseEvent) { h.Freeze(state.FreezePointer, false) }
		page.StyleFunc = func() core.Style { return core.Style{FocusVisible: ui.FocusRing(-2)} }
		page.Children = append(page.Children, core.Show{When: p.focused.Get, Then: func(cx *core.Scope) core.Node {
			return shortcuts.ListBindings(app, state.ListHome, func(id string) {
				if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
					a.Run(app)
				}
			})
		}})
	}
	return core.View{Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{page}}
}

// phoneHomeFilter names the one section the list narrows to and shows them all again.
func phoneHomeFilter(cx *core.Scope, h *state.HomeState) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{TestID: "home-filter", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
		phone.Label(func() string { return homeSectionTitle(cx, h.Filter.Get()) }, phone.TypeName.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}), colors.Text, 1),
		phone.IconButton{TestID: "home-filter-clear", Icon: lucide.X, Size: 20, Label: func() string { return locales.HomeFilterClear(cx) }, OnPress: func() { h.Filter.Set("") }},
	}}
}

// section is a section's header and rows. With nothing to answer, a line says so in place of Needs you.
func (p *phoneHomeList) section(cx *core.Scope, sec func() state.HomeSectionView, index func() int, roomy func() bool) core.Node {
	h := p.app.Home
	key := sec().Key
	suffix := homeSectionSuffix(key)
	clear := func() bool { return key == state.HomeNeedsYou && len(sec().Rows) == 0 }
	return core.View{TestID: "home-section-" + suffix, StyleFunc: func() core.Style {
		// Under the page's header a section's own space above it is too much.
		if index() == 0 && !clear() && h.Filter.Get() == "" && len(h.Dispatches()) == 0 {
			return core.Style{Margin: core.Edges{Top: -7}}
		}
		return core.Style{}
	}, Children: []core.Node{
		core.Show{When: clear, Then: func(cx *core.Scope) core.Node {
			return phone.AllClear(cx, "home-all-clear")
		}, Else: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.SectionHeader(cx, func() string { return homeSectionTitle(cx, key) }, func() string { return strconv.Itoa(max(sec().Count, len(sec().Rows)-phoneSubs(sec().Rows))) }),
				core.View{Children: []core.Node{core.Each(func() []state.HomeRow { return sec().Rows }, func(r state.HomeRow) string { return r.Key }, func(cx *core.Scope, row func() state.HomeRow, _ func() int) core.Node {
					return phone.Lined(cx, p.row(cx, row, roomy))
				})}},
			}
		}},
		core.Show{When: func() bool { return sec().More > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{AlignItems: core.AlignStart, Padding: core.Edges{Left: phone.TextEdge - 8}}, Children: []core.Node{
				phone.TextAction(cx, "home-show-more-"+suffix, func() string { return locales.HomeShowMore(cx, sec().More) }, func() { h.Toggle(state.HomeMoreKey(key)) }),
			}}
		}},
	}}
}

// phoneSubs is how many of rows are sub-agents', which a section does not count.
func phoneSubs(rows []state.HomeRow) int {
	n := 0
	for _, r := range rows {
		if r.Sub {
			n++
		}
	}
	return n
}

func phoneBadge(kind state.AttentionKind) phone.Badge {
	switch kind {
	case state.AttentionPermission:
		return phone.Approve
	case state.AttentionQuestion:
		return phone.Question
	case state.AttentionFailed, state.AttentionUsageLimited:
		return phone.Failed
	case state.AttentionReady:
		return phone.Done
	case state.AttentionWorking:
		return phone.Working
	}
	return phone.NoBadge
}

// phoneAgentLogo is the mark of the agent provider, and of the one it extends, where the app knows it.
func phoneAgentLogo(cx *core.Scope, app *state.AppState, provider func() string) func() *core.SVG {
	return func() *core.SVG {
		id, extends := provider(), ""
		for _, p := range app.Providers.Get() {
			if p.Provider == id {
				extends = p.Extends
			}
		}
		return phone.AgentLogo(id, extends, cx.Dark())
	}
}

// row is one workspace, or one more agent of the workspace above it: a tap opens it, a long press or a secondary click its menu.
func (p *phoneHomeList) row(cx *core.Scope, row func() state.HomeRow, roomy func() bool) core.Node {
	app, h := p.app, p.app.Home
	colors := phone.ColorsOf(cx)
	key := row().Key
	wsID, sub := row().Workspace.ID, row().Sub
	title := func() string {
		r := row()
		if r.Sub {
			return nonEmptyStr(r.Agent.Title, r.Agent.Provider, r.Agent.ID)
		}
		return nonEmptyStr(r.Workspace.Title, r.Workspace.ID)
	}
	place := func() string {
		r := row()
		switch {
		case r.Sub:
			return ""
		case r.Workspace.SnoozedUntil != nil:
			return shellkit.SnoozedLabel(cx, r.Workspace)
		}
		out := ""
		for _, pr := range app.Projects.Get() {
			if pr.ID == r.Workspace.ProjectID {
				out = pr.Name
			}
		}
		if r.HostID == "" {
			return out
		}
		// The header names the current computer, so only another one's rows say where they are.
		host, _ := homeRowHost(app, r)
		if r.Offline {
			host += " · " + locales.HomeHostOffline(cx)
		}
		return host
	}
	avatar := phone.Avatar{Name: title, Logo: phoneAgentLogo(cx, app, func() string { return row().Agent.Provider }), Badge: func() phone.Badge {
		if p.outcome(key) != "" {
			return phone.Working
		}
		return phoneBadge(row().Kind)
	}}
	label := func() string {
		parts := []string{title(), theme.AttentionLabel(cx, row().Kind)}
		if s := place(); s != "" {
			parts = append(parts, s)
		}
		return strings.Join(parts, ", ")
	}
	open := func() {
		if r := core.Untracked(cx, row); r.Offline {
			app.OpenHostSettings(r.HostID)
		} else {
			h.OpenRow(r)
		}
	}
	type shape struct {
		kind state.SlotCardKind
		card string
		plan bool
	}
	of := core.NewMemo(cx, func() shape {
		r := row()
		if !r.HasCard {
			return shape{}
		}
		return shape{r.Card.Kind, r.Card.Key, r.Card.Kind == state.SlotQuestion && r.Card.Question.Kind == state.QuestionKindPlan}
	})
	// Only shape may be tracked here: a row that reads its own news while it is built is built again under the finger.
	content := core.Dynamic(func(cx *core.Scope) core.Node {
		s := of.Get()
		if s.card == "" {
			return phone.Row{TestID: "home-select-" + key, LabelFunc: label, Avatar: avatar, Title: title, Place: place, Roomy: roomy, OnPress: open,
				Detail: func() string {
					if r := row(); r.Kind == state.AttentionUsageLimited && r.Agent.LastError == "" {
						return theme.AttentionLabel(cx, r.Kind)
					}
					return strings.Join(strings.Fields(row().Summary()), " ")
				},
				Action: &phone.RowAction{TestID: "home-done-" + key, Text: func() string { return locales.InboxMarkDone(cx) },
					Shown:    func() bool { r := row(); return r.Kind == state.AttentionReady && r.HostID == "" && !r.Sub },
					Disabled: func() bool { return !phone.Online(app) || !app.Shell.CanComplete(wsID) },
					OnPress:  func() { h.DoneWorkspaces(h.SnoozeTargets(wsID)) }}}
		}
		fits := core.NewSignal(cx, true)
		ask := phone.AskRow{TestID: "home-select-" + key, LabelFunc: label, Avatar: avatar, Title: title, Place: place, Nested: sub, DetailLines: 3, OnPress: open,
			Faded: func() bool { return p.outcome(key) != "" },
			Action: &phone.RowAction{TestID: "home-expand-" + key, Text: func() string { return locales.HomeMoreAgents(cx, len(row().Subs)) },
				Shown:   func() bool { r := row(); return len(r.Subs) > 0 && !r.Sub },
				OnPress: func() { h.Toggle(key) }},
			Below: p.answers(cx, key, row, open, fits.Get)}
		if s.kind == state.SlotPermission {
			ask.OnFits = fits.Set
			ask.Detail = func() string { perm := row().Card.Permission; return nonEmptyStr(perm.Title, perm.ToolName) }
			ask.Command = func() string {
				perm := row().Card.Permission
				if c := nonEmptyStr(perm.Command, perm.FilePath, perm.Description); c != perm.Title {
					return c
				}
				return ""
			}
			return ask
		}
		ask.Strong = true
		ask.Detail = func() string {
			q := row().Card.Question
			if i := app.QuestionAnswerOf(row().Card.DraftQuestion()).Active; !s.plan && i < len(q.Questions) && q.Questions[i].Question != "" {
				return q.Questions[i].Question
			}
			return row().Card.Summary()
		}
		return ask
	})
	highlight := func() core.Style {
		switch {
		case p.touch:
		case h.IsMarked(wsID) && !row().Sub:
			return core.Style{Background: colors.Raised()}
		case p.focused.Get() && h.IsSelected(key):
			return core.Style{Background: colors.Inset()}
		}
		return core.Style{}
	}
	// A swipe puts the workspace off or finishes it, and never answers what it asks.
	// Memos, as what the actions read builds them again: news of the row must not take one from under the finger.
	own := core.NewMemo(cx, func() bool { r := row(); return phone.Online(app) && r.HostID == "" && !r.Sub }).Get
	ready := core.NewMemo(cx, func() bool { return row().Kind == state.AttentionReady && app.Shell.CanComplete(wsID) }).Get
	swipe := ui.SwipeActions{Child: content, NoContextMenu: true, FullSwipeDisabled: true, Disabled: func() bool { return !own() },
		ContentStyleFunc: func() core.Style {
			if s := highlight(); s.Background != 0 {
				return s
			}
			return core.Style{Background: colors.Background()}
		},
		TrailingFunc: func() []ui.SwipeAction {
			if !own() {
				return nil
			}
			out := []ui.SwipeAction{{Name: "snooze", LabelFunc: func() string { return locales.InboxSnooze(cx) }, Icon: lucide.Clock, OnPress: func() { h.SnoozeMenu.Set(wsID) }}}
			if ready() {
				out = append(out, ui.SwipeAction{Name: "done", LabelFunc: func() string { return locales.InboxMarkDone(cx) }, Icon: lucide.Check, Variant: ui.SwipeActionSuccess, OnPress: func() { h.DoneWorkspaces(h.SnoozeTargets(wsID)) }})
			}
			return out
		}}
	return ui.ContextMenu{TestID: "home-row-menu-" + key, Children: homeRowMenu(cx, app, row), Trigger: core.View{TestID: "home-row-" + key,
		StyleFunc: highlight,
		Children: []core.Node{
			swipe,
			// The choices of a swipe's or the keyboard's snooze.
			core.Show{When: func() bool { return h.SnoozeMenu.Get() == wsID && !row().Sub }, Then: func(cx *core.Scope) core.Node {
				return motion.Menu{TestID: "home-snooze-" + key, Open: func() bool { return true }, LabelFunc: func() string { return locales.InboxSnooze(cx) }, Face: core.View{},
					OnOpenChange: func(on bool, _ base.Reason) {
						if !on {
							h.SnoozeMenu.Set("")
						}
					},
					Children: []core.Node{shellkit.SnoozeItems(cx, app, func() protocol.Workspace { return row().Workspace }, func() []string { return h.SnoozeTargets(wsID) }, func() { h.SnoozeMenu.Set("") })}}
			}},
		},
	}}
}

// answers are a waiting row's buttons, and once one is pressed what it did. A question's are its options, a plan's Open and Approve; what the list cannot answer in full opens the workspace.
func (p *phoneHomeList) answers(cx *core.Scope, key string, row func() state.HomeRow, open func(), fits func() bool) core.Node {
	app := p.app
	off := func() bool { return !phone.Online(app) || row().Offline }
	give := func(outcome func(*core.Scope) string, act func(state.SlotCard) bool) func() {
		return func() {
			r := core.Untracked(cx, row)
			text := ""
			if outcome != nil {
				text = outcome(cx)
			}
			p.answer(r, text, func() bool { return act(r.Card) })
		}
	}
	button := func(id string, text func(*core.Scope) string, kind phone.Kind, press func()) phone.Button {
		return phone.Button{TestID: id + key, Text: func() string { return text(cx) }, Kind: kind, Disabled: off, OnPress: press}
	}
	chat := func(id string, text func(*core.Scope) string) phone.Button {
		b := button(id, text, phone.Secondary, open)
		b.Disabled = nil
		return b
	}
	// The buttons are built again only when what they offer changes: a row's other news must not take one from under the finger, or close a menu.
	type offer struct {
		outcome, card, picked string
		offline, fits         bool
		active, options       int
	}
	of := core.NewMemo(cx, func() offer {
		r := row()
		o := offer{outcome: p.outcome(key), card: r.Card.Key, offline: r.Offline, fits: fits()}
		if r.Card.Kind != state.SlotQuestion || r.Card.Question.Kind == state.QuestionKindPlan {
			return o
		}
		answer := app.QuestionAnswerOf(r.Card.DraftQuestion())
		o.active = answer.Active
		if qs := r.Card.Question.Questions; o.active < len(qs) {
			o.picked = answer.Picked[state.QuestionAnswerKey(qs[o.active])]
			for o.options < len(qs[o.active].Options) && app.CardOffers(r.Card, "option."+strconv.Itoa(o.options+1)) {
				o.options++
			}
		}
		return o
	})
	return core.View{TestID: "home-decisions-" + key, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
		o := of.Get()
		if o.outcome != "" {
			return phone.Outcome(cx, "home-outcome-"+key, func() string { return o.outcome })
		}
		r := core.Untracked(cx, row)
		if o.offline {
			// The row says which computer is away, and this leads to its connection.
			return phone.Button{TestID: "home-offline-" + key, Icon: lucide.WifiOff, Text: func() string { return locales.HomeHostOffline(cx) }, OnPress: open}
		}
		switch {
		case r.Card.Kind == state.SlotPermission:
			allow := button("home-approve-", locales.PermissionAllowOnce, phone.Primary, give(locales.PhoneAllowedOnce, func(c state.SlotCard) bool { return app.ApproveCard(c, false) }))
			if !o.fits {
				allow = chat("home-review-", locales.PhoneReviewCommand)
			}
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				phone.Halves(cx, button("home-deny-", locales.PermissionDeny, phone.Secondary, give(locales.PhoneDenied, app.DenyCard)), allow),
				p.more(cx, key, off, fits, open, give(locales.PhoneAnswered, func(c state.SlotCard) bool { return app.ApproveCard(c, true) })),
			}}
		case r.Card.Question.Kind == state.QuestionKindPlan:
			return phone.Halves(cx, chat("home-plan-", locales.ShellOpen), button("home-approve-", locales.StudioControlApprovePlan, phone.Primary, give(locales.PhoneAnswered, func(c state.SlotCard) bool { return app.ApproveCard(c, false) })))
		}
		qs := r.Card.Question.Questions
		last := o.active == len(qs)-1
		// A choice of several is sent with its own button, which only the last question has.
		if o.options == 0 || (qs[o.active].MultiSelect && !last) {
			return chat("home-reply-", locales.HomeReply)
		}
		item := qs[o.active]
		picked := strings.Split(o.picked, ", ")
		var options []core.Node
		for i, choice := range item.Options[:o.options] {
			n := i + 1
			var outcome func(*core.Scope) string
			if last && !item.MultiSelect {
				outcome = locales.PhoneAnswered
			}
			b := phone.Button{TestID: "home-option-" + key + "-" + strconv.Itoa(n), Text: func() string { return choice.Label }, Grow: true, Disabled: off, OnPress: give(outcome, func(c state.SlotCard) bool { return app.PickCardOption(c, n) })}
			if item.MultiSelect && slices.Contains(picked, choice.Label) {
				b.Icon = lucide.Check
			}
			options = append(options, b)
		}
		if !item.MultiSelect {
			return phone.Buttons(options...)
		}
		return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
			phone.Buttons(options...),
			button("home-submit-", locales.AgentSend, phone.Primary, give(locales.PhoneAnswered, func(c state.SlotCard) bool { return app.ApproveCard(c, false) })),
		}}
	})}}
}

// more holds the answers a permission needs less often. Without the whole command in view nothing allows it for good.
func (p *phoneHomeList) more(cx *core.Scope, key string, off, fits func() bool, open, always func()) core.Node {
	shown := core.NewSignal(cx, false)
	return core.View{Style: core.Style{Margin: core.Edges{Left: -8, Right: -10}, FlexShrink: core.NoShrink}, Children: []core.Node{motion.Menu{
		TestID: "home-more-" + key, LabelFunc: func() string { return locales.HomeMoreActions(cx) }, Open: shown.Get, OnOpenChange: func(o bool, _ base.Reason) { shown.Set(o) },
		// The target reaches into the gap beside Allow once, which the dots keep.
		Face: core.View{Style: core.Style{Padding: core.Edges{Left: 8}}, Children: []core.Node{phone.MenuIcon(cx, lucide.Ellipsis, 20, phone.Target-8)}},
		Children: []core.Node{
			core.Show{When: fits, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{TestID: "home-allow-always-" + key, Icon: lucide.ShieldCheck, Disabled: off, TextFunc: func() string { return locales.PermissionAllowAlways(cx) }, OnSelect: always}
			}},
			motion.MenuItem{TestID: "home-chat-" + key, Icon: lucide.MessageCircle, TextFunc: func() string { return locales.StudioControlOpenChat(cx) }, OnSelect: open},
		},
	}}}
}

// phoneDispatchRows are the tasks being started, or stopped on the way, which the composer retries, restores and discards.
func phoneDispatchRows(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	return core.Show{When: func() bool { return len(h.Dispatches()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "home-dispatching", Children: []core.Node{core.Each(h.Dispatches, func(r state.HomeDispatch) string { return r.Key }, func(cx *core.Scope, item func() state.HomeDispatch, _ func() int) core.Node {
			key := item().Key
			return phone.Lined(cx, phone.Row{TestID: "home-dispatch-row-" + key,
				Avatar: phone.Avatar{Name: func() string { return item().ProjectName }, Logo: phoneAgentLogo(cx, app, func() string { return item().Provider }), Badge: func() phone.Badge {
					if h.Running(key) {
						return phone.Working
					}
					return phone.Failed
				}},
				Title:   func() string { return strings.TrimSpace(item().Text) },
				Place:   func() string { return item().ProjectName },
				Detail:  func() string { return strings.ReplaceAll(dispatchStatus(cx, h, item()), "\n", " · ") },
				OnPress: func() { app.Shell.ComposeOpen.Set(true) }})
		})}}
	}}
}
