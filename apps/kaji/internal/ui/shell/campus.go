package shell

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

type location struct {
	nav                    state.NavSection
	room, guide            string
	title, prompt, journal func(*core.Scope) string
	icon                   func() *core.SVG
}

var campus = []location{
	{state.NavHome, "plaza", "Mira", locales.CampusPlaza, locales.CampusWelcome, locales.NavHome, lucide.Compass},
	{state.NavProjects, "archive", "Ken", locales.CampusProjects, locales.CampusFind, locales.NavProjects, lucide.FolderGit2},
	{state.NavBotHub, "guild", "Luna", locales.CampusBots, locales.CampusRecruit, locales.BotsSectionTitle, lucide.UsersRound},
	{state.NavStudio, "product", "Mira", locales.CampusStudio, locales.StudioPitch, locales.NavStudio, lucide.Gamepad2},
	{state.NavWorkspace, "atelier", "Ken", locales.CampusAtelier, locales.CampusCraft, locales.NavWorkspaces, lucide.Hammer},
	{state.NavFleet, "observatory", "Ken", locales.CampusFleet, locales.CampusWatch, locales.NavFleet, lucide.Telescope},
	{state.NavAutomations, "mill", "Mira", locales.CampusMill, locales.CampusClock, locales.NavAutomations, lucide.Timer},
	{state.NavSettings, "relay", "Luna", locales.CampusRelay, locales.CampusTune, locales.NavSettings, lucide.Radio},
}

func place(nav state.NavSection) location {
	for _, d := range campus {
		if d.nav == nav.Canonical() {
			return d
		}
	}
	return campus[0]
}

type choice struct {
	title string
	icon  func() *core.SVG
	act   func()
}
type visitor struct {
	name, line string
	choices    []choice
}

var (
	ocean = core.RGB(0x102039)
	veil  = core.RGBA(0x102039, .93)
	ivory = func() core.Color { return core.RGB(0xfff9e9) }
	amber = func() core.Color { return core.RGB(0xffda8e) }
	ink   = func() core.Color { return ocean }
	mint  = func() core.Color { return core.RGB(0x78e8d3) }
)

type journey struct {
	app *state.AppState
	cx  *core.Scope
	// The destination is independent of the operational panel. Walking around
	// must never change the user's current checkout or create a workspace.
	here      *core.Signal[state.NavSection]
	speaking  *core.Signal[int]
	journal   *core.Persisted[bool]
	visited   *core.Persisted[[]string]
	returning bool
}

func newJourney(cx *core.Scope, app *state.AppState) *journey {
	j := &journey{app: app, cx: cx, here: core.NewSignal(cx, app.ActiveNav.GetUntracked().Canonical()), speaking: core.NewSignal(cx, -1),
		journal: core.NewPersisted(cx, "kaji.campus.journal", false, core.PersistOptions{}),
		visited: core.NewPersisted(cx, "kaji.campus.visited", []string(nil), core.PersistOptions{})}
	// Explicit navigation via a notification, shortcut or another pane always
	// reaches its target, even when a player previously left the journal closed.
	last := app.ActiveNav.GetUntracked()
	cx.Effect(func() {
		nav := app.ActiveNav.Get()
		if nav == last {
			return
		}
		last = nav
		cx.Untrack(func() {
			if app.CompactLayout.Get() {
				return
			}
			j.speaking.Set(-1)
			j.here.Set(nav.Canonical())
			if j.returning {
				j.returning = false
				return
			}
			if nav != state.NavStudio {
				j.setJournal(true)
			}
		})
	})
	cx.Effect(func() {
		if app.Home.FocusDispatch.Get() && app.HomeShown() && !app.CompactLayout.Get() {
			cx.Untrack(func() { j.setJournal(true) })
		}
	})
	return j
}

func (j *journey) setJournal(on bool) {
	if j.journal.GetUntracked() != on {
		_ = j.journal.Set(on)
	}
}
func (j *journey) stamp(room string) {
	v := j.visited.GetUntracked()
	if !slices.Contains(v, room) {
		_ = j.visited.Set(append(slices.Clone(v), room))
	}
}
func (j *journey) travel(nav state.NavSection) {
	j.speaking.Set(-1)
	j.here.Set(nav)
	if nav == state.NavStudio {
		j.stamp("product")
		j.app.ActiveNav.Set(nav)
	}
}

func (j *journey) desk(nav state.NavSection) {
	j.speaking.Set(-1)
	j.stamp(place(nav).room)
	if nav == state.NavStudio {
		j.travel(nav)
		return
	}
	if nav == state.NavWorkspace && j.app.SelectedWorkspaceID.GetUntracked() == "" {
		for _, w := range j.app.Workspaces.GetUntracked() {
			if !w.Archived {
				j.app.SelectWorkspace(w.ID)
				j.setJournal(true)
				return
			}
		}
		j.app.NewWorkspaceOpen.Set(true)
		return
	}
	j.app.ActiveNav.Set(nav)
	j.here.Set(nav)
	j.setJournal(true)
}

func (j *journey) visitors() []visitor {
	cx, a := j.cx, j.app
	d := place(j.here.Get())
	lead := visitor{name: d.guide, line: d.prompt(cx), choices: []choice{{d.journal(cx), d.icon, func() { j.desk(d.nav) }}}}
	add := func(title string, icon func() *core.SVG, act func()) {
		lead.choices = append(lead.choices, choice{title, icon, act})
	}
	var people []visitor
	guest := func(name, line string, choices ...choice) {
		if len(people) < 3 {
			people = append(people, visitor{name, line, choices})
		}
	}
	open := func(nav state.NavSection, act func()) func() { return func() { j.desk(nav); act() } }
	station := func(k state.PaneKind) choice {
		icon, label := shellkit.PaneMeta(cx, k)
		return choice{label(), icon, func() {
			a.OpenPane(k)
			if a.ActiveNav.GetUntracked() == state.NavWorkspace {
				j.setJournal(true)
			}
		}}
	}
	switch d.nav {
	case state.NavHome:
		add(locales.HomeDispatch(cx), lucide.Send, open(state.NavHome, func() { a.Home.Show(true) }))
		add(locales.NavStudio(cx), lucide.Crown, func() { j.travel(state.NavStudio) })
		guest("Ken", locales.CampusFind(cx), choice{locales.CampusProjects(cx), lucide.FolderGit2, func() { j.travel(state.NavProjects) }})
		guest("Luna", locales.CampusWatch(cx), choice{locales.CampusFleet(cx), lucide.Telescope, func() { j.travel(state.NavFleet) }}, choice{locales.NavUsage(cx), lucide.ChartColumn, func() { a.UsageOpen.Set(true) }})
	case state.NavProjects:
		add(locales.ShellAddProject(cx), lucide.FolderPlus, func() { a.Shell.AddProjectTab.Set(state.AddProjectFolder); a.Shell.AddProjectOpen.Set(true) })
		for _, p := range a.Projects.Get() {
			guest(p.Name, p.Path, choice{locales.CampusInspect(cx), lucide.FolderGit2, open(d.nav, func() { a.SelectedProjID.Set(p.ID); a.ProjectsTab.Set(state.ProjectsTabList) })},
				choice{locales.HomeDispatch(cx), lucide.Send, open(state.NavHome, func() { a.Home.SetProject(p.ID); a.Home.Show(true) })})
			if len(people) == 3 {
				break
			}
		}
	case state.NavBotHub:
		add(locales.BotsNewBot(cx), lucide.UserPlus, func() { a.Bots.OpenNewBot("templates") })
		add(locales.BotsNewGroup(cx), lucide.UsersRound, func() { a.Bots.NewBotGroupOpen.Set(true) })
		for _, b := range a.Bots.SortedBots() {
			line := b.Purpose
			if line == "" {
				line = b.Provider + " · " + b.Model
			}
			guest(b.Name, line, choice{locales.StudioTalk(cx), lucide.MessageCircle, open(d.nav, func() { a.Bots.SelectBot(b.ID) })})
			if len(people) == 3 {
				break
			}
		}
	case state.NavFleet:
		add(locales.FleetKpiAttention(cx), lucide.Bell, open(state.NavHome, func() { a.Home.ShowFiltered(state.HomeNeedsYou) }))
		add(locales.NavUsage(cx), lucide.ChartColumn, func() { a.UsageOpen.Set(true) })
		for _, r := range a.Home.Rows.Get() {
			if r.Sub || r.Offline {
				continue
			}
			guest(r.Workspace.Title, r.Summary(), choice{locales.CampusInspect(cx), lucide.MessageCircle, func() { a.Home.OpenRow(r); j.setJournal(true) }})
			if len(people) == 3 {
				break
			}
		}
	case state.NavWorkspace:
		lead.choices = append(lead.choices, station(state.PaneChat), station(state.PaneDiff))
		guest("Aya", locales.CampusCraft(cx), station(state.PaneDesign), station(state.PaneEditor), station(state.PaneBrowser))
		guest("Sol", locales.CampusCraft(cx), station(state.PaneTerminal), station(state.PaneScripts), station(state.PaneGit))
		guest("Noa", locales.CampusSession(cx), choice{locales.ImportSessionTitle(cx), lucide.ClockFading, func() { a.ImportSessionOpen.Set(true) }})
	case state.NavAutomations:
		schedules := choice{locales.NavSchedules(cx), lucide.CalendarClock, open(d.nav, func() { a.OpenAutomations(state.AutomationsSchedules) })}
		workflows := choice{locales.NavWorkflows(cx), lucide.Workflow, open(d.nav, func() { a.OpenAutomations(state.AutomationsWorkflows) })}
		lead.choices = append(lead.choices, schedules, workflows)
		guest("Sol", fmt.Sprintf("%s  ·  %d", schedules.title, len(a.Schedules.Get())), schedules)
		guest("Noa", fmt.Sprintf("%s  ·  %d", workflows.title, len(a.Workflows.Get())), workflows)
	case state.NavSettings:
		setting := func(id, label string, icon func() *core.SVG) choice {
			return choice{label, icon, open(d.nav, func() { a.SettingsSection.Set(id) })}
		}
		guest("Aya", locales.CampusEquip(cx), setting(state.SettingsAppearance, locales.SettingsAppearance(cx), lucide.Palette), setting(state.SettingsPlugins, locales.SettingsPlugins(cx), lucide.Puzzle))
		guest("Sol", locales.CampusMessage(cx), setting(state.SettingsHosts, locales.SettingsHosts(cx), lucide.Server), setting(state.SettingsDevices, locales.SettingsDevices(cx), lucide.Monitor), choice{locales.NavRemoteDesktop(cx), lucide.Radio, a.RemoteDesktop.Show})
		guest("Noa", locales.CampusEnergy(cx), setting(state.SettingsProviders, locales.SettingsProviders(cx), lucide.Bot), choice{locales.NavUsage(cx), lucide.ChartColumn, func() { a.UsageOpen.Set(true) }})
	}
	return append([]visitor{lead}, people...)
}

func (j *journey) status(d location) string {
	cx, a := j.cx, j.app
	count := func(label string, n int) string { return fmt.Sprintf("%s  ·  %d", label, n) }
	switch d.nav {
	case state.NavHome, state.NavFleet:
		return count(locales.FleetKpiAttention(cx), len(a.Home.Waiting()))
	case state.NavProjects:
		return count(locales.NavProjects(cx), len(a.Projects.Get()))
	case state.NavBotHub:
		return count(locales.BotsSectionTitle(cx), len(a.Bots.Bots.Get()))
	case state.NavWorkspace:
		if w := a.SelectedWorkspace(); w != nil {
			_, label := shellkit.PaneMeta(cx, a.ActivePane.Get())
			return w.Title + "  ·  " + label()
		}
		return count(locales.NavWorkspaces(cx), len(a.Workspaces.Get()))
	case state.NavAutomations:
		return count(locales.NavSchedules(cx), len(a.Schedules.Get())) + "   " + count(locales.NavWorkflows(cx), len(a.Workflows.Get()))
	case state.NavSettings:
		return a.ActiveHostName()
	}
	return d.title(cx)
}

func (j *journey) progress() string {
	n := len(j.visited.Get())
	if n >= len(campus) {
		return locales.CampusComplete(j.cx)
	}
	return fmt.Sprintf("%s  %d / %d", locales.CampusStamps(j.cx), n, len(campus))
}

func (j *journey) xp() int {
	total := 0
	for _, it := range j.app.Bots.StudioItems.Get() {
		if it.Studio != nil && it.Status == protocol.BotItemClosed && it.Studio.Phase == "review" {
			total += 100 + 25*len(it.Studio.Hires)
		}
	}
	return total
}

// badge is a keyboard-accessible HUD action. Only the inner controls accept
// presses so the ground and employees remain clickable around them.
func badge(id string, icon func() *core.SVG, label func() string, primary bool, act func()) motion.Button {
	fg, bg := ivory, veil
	if primary {
		fg, bg = ink, amber()
	}
	return motion.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { act() }, Style: core.Style{
		Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, CornerRadius: 22, Padding: core.Symmetric(10, 15), Background: bg, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1), Hover: &core.Style{Opacity: core.Alpha(.87)}},
		Children: []core.Node{ui.Icon(icon, 16, fg), core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: fg(), FlexShrink: core.Shrink(1)}}}}
}

func (j *journey) world(cx *core.Scope, journal func(*core.Scope) core.Node) core.Node {
	a := j.app
	// One subscription per active host, so a commission sent from a console
	// can update the score without entering the product studio.
	_ = state.NewStudio(cx, a)
	cast := core.NewMemoFunc(cx, j.visitors, nil)
	// A remote update can reorder the guest list. Never let an open
	// conversation silently target the new occupant of the same position.
	var guestName, guestHost string
	cx.Effect(func() {
		i := j.speaking.Get()
		if i <= 0 {
			return
		}
		team := cast.Get()
		if i >= len(team) || guestName != team[i].name || guestHost != a.ActiveHostID.Get() {
			j.speaking.Set(-1)
		}
	})
	room := func() location {
		if j.journal.Get() {
			return j.current(false)
		}
		return place(j.here.Get())
	}
	talk := func(i int) {
		if i >= 0 && i < len(cast.Get()) {
			guestName, guestHost = cast.Get()[i].name, a.ActiveHostID.GetUntracked()
			j.stamp(room().room)
			j.speaking.Set(i)
		}
	}
	floor := core.NewMemo(cx, func() studio.Floor {
		if j.journal.Get() {
			d := room()
			f := studio.Floor{Room: d.room, Portrait: true, Menu: true, Names: [4]string{d.guide}, Active: -1}
			for i, v := range cast.Get() {
				f.Names[i] = v.name
			}
			if len(a.Home.Waiting()) > 0 {
				f.Active = 0
			}
			return f
		}
		f := studio.Floor{Room: room().room, Selected: j.speaking.Get(), Active: -1, Menu: j.speaking.Get() >= 0 || a.ImportSessionOpen.Get() || a.Bots.NewBotGroupOpen.Get() || a.Shell.PanePicker.Get() != "" || a.PairDialogOpen.Get() || a.CommandOpen.Get() || a.UsageOpen.Get() || a.NewWorkspaceOpen.Get() || a.Shell.OnboardingOpen.Get() || a.Bots.NewBotOpen.Get() || a.Shell.AddProjectOpen.Get() || a.RemoteDesktop.Open.Get()}
		if f.Selected < 0 {
			f.Selected = 0
		}
		for i, n := range cast.Get() {
			f.Names[i] = n.name
		}
		if len(a.Home.Waiting()) > 0 && (room().nav == state.NavFleet || room().nav == state.NavHome) {
			f.Active = 0
		}
		return f
	})
	var stops []core.Node
	for _, d := range campus {
		active := func() bool { return d.nav == room().nav }
		tint := func() core.Color {
			if active() {
				return ink()
			}
			return ivory()
		}
		stops = append(stops, motion.Button{TestID: "travel-" + d.room, LabelFunc: func() string { return d.title(cx) }, Selected: active, OnPress: func(core.PressEvent) { j.travel(d.nav) },
			Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 16, Gap: 6, MinWidth: core.Pt(0), FlexBasis: core.Pt(0), FlexGrow: 1, Padding: core.Symmetric(11, 1), Hover: &core.Style{Background: core.RGBA(0xffffff, .14)}},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: amber(), Hover: &core.Style{Background: amber()}}
				}
				return core.Style{}
			},
			Children: []core.Node{
				ui.Icon(d.icon, 20, tint),
				core.Text{ContentFunc: func() string { return d.title(cx) }, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignCenter}, StyleFunc: ui.Colored(tint)},
				core.Show{When: func() bool { return slices.Contains(j.visited.Get(), d.room) }, Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(7), Top: core.Pt(6), Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: core.RGB(0x32c9ad)}}
				}},
			}})
	}
	// The renderer stays mounted through every desk and tab change. Resize
	// its viewport to the guide portrait while the journal is open.
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Background: ocean}, Children: []core.Node{
		core.View{StyleFunc: func() core.Style {
			if j.journal.Get() {
				return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Height: core.Pt(j.bannerHeight() - 4), CornerRadius: 12, Overflow: core.Hidden}
			}
			return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
		}, Children: []core.Node{studio.Stage(cx, "campus", floor.Get, talk)}},
		core.Show{When: j.journal.Get, Then: journal, Else: func(cx *core.Scope) core.Node {
			return core.View{TestID: "campus", Style: core.Style{PointerEvents: core.PointerEventsBoxNone, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Overflow: core.Hidden}, Children: []core.Node{
				core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(18), Top: core.Pt(16), Right: core.Pt(18), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, Style: core.Style{Background: veil, CornerRadius: 22, Padding: core.Symmetric(10, 16), Gap: 5, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, Gap: 7, AlignItems: core.AlignCenter}, Children: []core.Node{ui.Icon(lucide.Crown, 18, amber), ui.Textf(func() string { return fmt.Sprintf("CEO   Lv.%d   ·   %d XP", 1+j.xp()/300, j.xp()) }, 13, ui.Medium, ivory)}},
						ui.Textf(j.progress, 12, ui.Medium, mint),
					}},
					core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, Style: core.Style{FlexGrow: 1, Height: core.Pt(40)}},
					badge("campus-search", lucide.Search, func() string { return locales.SearchEverywhere(cx) }, false, func() { a.CommandOpen.Set(true) }),
					badge("campus-journal", lucide.BookOpen, func() string { return locales.CampusJournal(cx) }, true, func() { j.desk(room().nav) }),
				}},
				core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(18), Top: core.Pt(92), MaxWidth: core.Pct(38), Padding: core.Symmetric(11, 16), Background: veil, CornerRadius: 15, Gap: 4}, Children: []core.Node{
					ui.Textf(func() string { return room().title(cx) }, 18, ui.Medium, amber),
					core.Text{ContentFunc: func() string { return j.status(room()) }, MaxLines: 2, Style: core.Style{FontSize: 13, Color: ivory()}},
				}},
				core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(14), Right: core.Pt(14), Bottom: core.Pt(16), AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						i, team := j.speaking.Get(), cast.Get()
						if i < 0 || i >= len(team) {
							return core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
								badge("campus-talk", lucide.MessageCircle, func() string { return room().guide + "   ·   " + locales.CampusTalk(cx) }, true, func() { talk(0) }),
								core.View{Style: core.Style{Background: veil, Padding: core.Symmetric(6, 12), CornerRadius: 15}, Children: []core.Node{ui.Textf(func() string { return locales.CampusGuide(cx) }, 12, ui.Regular, ivory)}},
							}}
						}
						n := team[i]
						var actions []core.Node
						for k, c := range n.choices {
							actions = append(actions, badge(fmt.Sprintf("campus-action-%d", k), c.icon, func() string { return c.title }, k == 0, func() { j.speaking.Set(-1); c.act() }))
						}
						return core.View{TestID: "campus-dialogue", Style: core.Style{Gap: 10, Width: core.Pct(100), MaxWidth: core.Pt(770), Padding: core.All(16), CornerRadius: 20, Background: veil}, Children: []core.Node{
							core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{ui.Icon(lucide.Sparkles, 18, amber),
								core.Text{Content: n.name, MaxLines: 1, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FontWeight: core.FontWeightSemibold, FontSize: 17, Color: amber()}},
								badge("campus-dismiss", lucide.X, func() string { return locales.ActionClose(cx) }, false, func() { j.speaking.Set(-1) }),
							}},
							core.Text{Content: n.line, MaxLines: 3, Style: core.Style{Color: ivory(), FontSize: 15}},
							core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: actions},
						}}
					}),
					core.View{TestID: "campus-map", Style: core.Style{Direction: core.Row, Width: core.Pct(100), MaxWidth: core.Pt(970), Background: veil, Padding: core.All(6), CornerRadius: 22, Gap: 3}, Children: stops},
				}},
			}}
		}}}}
}
