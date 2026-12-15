package shell

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/locales"
)

func (j *journey) current(phone bool) location {
	a := j.app
	if phone {
		switch a.Shell.MobileTab() {
		case state.MobileTabSpaces:
			return place(state.NavWorkspace)
		case state.MobileTabSettings:
			if a.Shell.MoreOpen.Get() {
				return place(state.NavSettings)
			}
		}
	}
	if a.HomeShown() {
		return place(state.NavHome)
	}
	return place(a.ActiveNav.Get())
}

// The guide tracks the actual tool, including deep links and keyboard navigation.
func (j *journey) objective(d location) string {
	a, cx := j.app, j.cx
	switch d.nav {
	case state.NavWorkspace:
		if a.CompactLayout.Get() && a.SidebarOpen.Get() {
			return locales.NavSpaces(cx)
		}
	case state.NavSettings:
		if a.Shell.MoreOpen.Get() {
			return a.ActiveHostName()
		}
		for _, sec := range state.SettingsSections {
			if sec.ID == a.SettingsSection.Get() {
				label, group, _ := screens.SettingsSectionInfo(cx, sec)
				if group != "" && group != label {
					return group + "  /  " + label
				}
				return label
			}
		}
	case state.NavAutomations:
		if a.AutomationsTab.Get() == state.AutomationsWorkflows {
			return fmt.Sprintf("%s  ·  %d", locales.NavWorkflows(cx), len(a.Workflows.Get()))
		}
		return fmt.Sprintf("%s  ·  %d", locales.NavSchedules(cx), len(a.Schedules.Get()))
	case state.NavProjects:
		switch a.ProjectsTab.Get() {
		case state.ProjectsTabCleanup:
			return locales.FleetViewCleanup(cx)
		case state.ProjectsTabArchived:
			return locales.SidebarArchived(cx)
		}
		for _, p := range a.Projects.Get() {
			if p.ID == a.SelectedProjID.Get() {
				return p.Name
			}
		}
	case state.NavFleet:
		label := locales.FleetViewLanes(cx)
		if a.FleetViewMode.Get() == "kanban" {
			label = locales.FleetViewKanban(cx)
		}
		return label + "  /  " + j.status(d)
	case state.NavBotHub:
		if b := a.Bots.SelectedBot(); b != nil {
			tab := map[state.BotTab]func(*core.Scope) string{state.BotTabHome: locales.BotsTabHome, state.BotTabItems: locales.BotsTabItems, state.BotTabMemory: locales.BotsTabMemory, state.BotTabAccess: locales.BotsTabAccess}[a.Bots.ActiveTab.Get()]
			if tab != nil {
				return b.Name + "  /  " + tab(cx)
			}
		}
		if g := a.Bots.SelectedGroup(); g != nil {
			tab := map[state.BotGroupTab]func(*core.Scope) string{state.BotGroupTabChat: locales.BotsGroupTabChat, state.BotGroupTabWork: locales.BotsGroupTabWork, state.BotGroupTabMemory: locales.BotsGroupTabMemory, state.BotGroupTabSettings: locales.BotsGroupTabSettings}[a.Bots.ActiveGroupTab.Get()]
			if tab != nil {
				return g.Name + "  /  " + tab(cx)
			}
		}
	}
	return j.status(d)
}

// Reserve space for the equipped tool before framing the live guide.
func (j *journey) guideWidth() core.Points {
	win := j.cx.Env().Window()
	if win.Height < 650 || j.app.Shell.FocusMode.Get() {
		return 0
	}
	needed := core.Points(780)
	if j.current(false).nav == state.NavFleet {
		needed = 1080
	}
	if j.app.SidebarOpen.Get() || j.details.Get() {
		needed += 260
	}
	if j.current(false).nav == state.NavWorkspace && (j.app.ExplorerOpen.Get() || j.app.SplitPane.Get() != "") {
		needed += 260
	}
	if win.Width < needed+260 {
		return 0
	}
	return min(400, win.Width*.28, win.Width-needed)
}

// The tool belt is outside the document. Switching tools keeps the live workspace and its unsent drafts mounted.
func (j *journey) toolbelt(cx *core.Scope) core.Node {
	a := j.app
	var tools []core.Node
	for i, c := range j.orders(place(state.NavWorkspace)) {
		k := shellkit.WorkspacePanes[i]
		active := func() bool { return a.ActivePane.Get() == k }
		tools = append(tools, motion.Button{TestID: "station-" + string(k), Label: c.title, Tooltip: core.Text{Content: c.title}, Selected: active, OnPress: func(core.PressEvent) { c.act() },
			Style: core.Style{FlexBasis: core.Pt(0), FlexGrow: 1, MinWidth: core.Pt(0), MaxWidth: core.Pt(96), AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(4, 1), CornerRadius: 16, BorderWidth: 1, BorderColor: core.Transparent},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: core.RGB(0x205461), BorderColor: amber()}
				}
				return core.Style{}
			},
			Children: []core.Node{
				motion.Miniature("pane-"+string(k), 44, 40),
				core.Text{Content: c.title, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold}, StyleFunc: func() core.Style {
					if active() {
						return core.Style{Color: amber()}
					}
					return core.Style{Color: ivory()}
				}},
			},
		})
	}
	return core.View{TestID: "atelier-belt", Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 10), FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Margin: core.Edges{Left: j.guideWidth()}} }, Children: tools}
}

func (j *journey) bannerHeight() core.Points {
	h := j.cx.Env().Window().Height
	if j.guideWidth() > 0 {
		return 86
	}
	if j.current(false).nav == state.NavWorkspace && h < 650 {
		return 90
	}
	if h < 650 || j.app.Shell.FocusMode.Get() {
		return 56
	}
	return min(160, max(100, h*.16))
}

func (j *journey) orders(d location) []choice {
	a, cx := j.app, j.cx
	usage := choice{locales.NavUsage(cx), lucide.ChartColumn, func() { a.UsageOpen.Set(true) }}
	attention := choice{locales.FleetKpiAttention(cx), lucide.Bell, func() { a.Home.ShowFiltered(state.HomeNeedsYou) }}
	switch d.nav {
	case state.NavHome:
		return []choice{{locales.HomeDispatch(cx), lucide.Send, func() { a.Home.Show(true) }}, attention}
	case state.NavProjects:
		return []choice{{locales.ShellAddProject(cx), lucide.FolderPlus, func() { a.Shell.AddProjectTab.Set(state.AddProjectFolder); a.Shell.AddProjectOpen.Set(true) }}, {locales.SidebarArchived(cx), lucide.ClockFading, func() { a.ProjectsTab.Set(state.ProjectsTabArchived) }}}
	case state.NavBotHub:
		return []choice{{locales.BotsNewBot(cx), lucide.UserPlus, func() { a.Bots.OpenNewBot("templates") }}, {locales.BotsNewGroup(cx), lucide.UsersRound, func() { a.Bots.NewBotGroupOpen.Set(true) }}}
	case state.NavWorkspace:
		var stations []choice
		for _, k := range shellkit.WorkspacePanes {
			icon, label := shellkit.PaneMeta(cx, k)
			stations = append(stations, choice{label(), icon, func() { a.OpenPane(k) }})
		}
		return stations
	case state.NavFleet:
		return []choice{attention, usage}
	case state.NavAutomations:
		return []choice{{locales.NavSchedules(cx), lucide.CalendarClock, func() { a.OpenAutomations(state.AutomationsSchedules) }}, {locales.NavWorkflows(cx), lucide.Workflow, func() { a.OpenAutomations(state.AutomationsWorkflows) }}}
	case state.NavSettings:
		return []choice{{locales.SettingsHosts(cx), lucide.Server, func() { a.SettingsSection.Set(state.SettingsHosts) }}, {locales.SettingsProviders(cx), lucide.Bot, func() { a.SettingsSection.Set(state.SettingsProviders) }}, usage}
	}
	return nil
}

func (j *journey) ribbon(cx *core.Scope, phone bool) core.Node {
	a := j.app
	d := func() location { return j.current(phone) }
	title := func() string { return d().title(cx) }
	detail := func() string { return j.objective(d()) }
	line := func(f func() string, col core.Color, size core.Points) core.Text {
		return core.Text{ContentFunc: f, MaxLines: 1, Style: core.Style{FontSize: size, Color: col, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)}}
	}
	if phone {
		return core.View{TestID: "campus-ribbon", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink, Gap: 8, Padding: core.Symmetric(5, 12), Background: ocean}, Children: []core.Node{
			j.gearKey("gear-radio", 34), orb("radio-return", lucide.Radio, func() string { return locales.CampusField(cx) }, 36, false, func() { j.travel(state.NavHome); j.setJournal(false) }),
			core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1), Gap: 2}, Children: []core.Node{
				line(a.ActiveHostName, mint(), 12), line(func() string {
					if d().nav == state.NavStudio || a.Shell.MoreOpen.Get() {
						return title()
					}
					return title() + "  ·  " + detail()
				}, ivory(), 12),
			}},
			badge("campus-radio", lucide.Crown, func() string {
				if d().nav == state.NavStudio {
					return locales.NavHome(cx)
				}
				return locales.CampusOrders(cx)
			}, true, func() {
				if d().nav == state.NavStudio {
					a.Shell.SelectMobileTab(state.MobileTabHome)
					return
				}
				a.SidebarOpen.Set(false)
				a.Shell.OpenMoreDestination(state.NavStudio)
			}),
		}}
	}
	actions := core.Dynamic(func(cx *core.Scope) core.Node {
		w := cx.Env().Window().Width
		if w < 885 && d().nav != state.NavWorkspace {
			return core.View{}
		}
		room := d()
		var actions []core.Node
		for i, c := range j.orders(room) {
			if room.nav == state.NavWorkspace {
				toggle := func(id string, icon func() *core.SVG, caption func(*core.Scope) string, open *core.Signal[bool]) core.Node {
					return orb("atelier-"+id, icon, func() string { return caption(cx) }, 34, open.Get(), func() { open.Update(func(on bool) bool { return !on }) })
				}
				actions = append(actions, toggle("tasks", lucide.UsersRound, locales.NavWorkspaces, a.SidebarOpen), toggle("files", lucide.FolderTree, locales.PaneFiles, a.ExplorerOpen), toggle("details", lucide.BookOpen, locales.SkyTools, j.details))
				if a.ActivePane.Get() != state.PaneChat && a.ActivePane.Get() != state.PaneDesign && !j.details.Get() {
					actions = append(actions, toggle("message", lucide.MessageCircle, locales.PaneChat, j.message))
				}
				break
			} else {
				if i >= 2 || (w < 1100 && i >= 1) {
					break
				}
				actions = append(actions, badge(fmt.Sprintf("order-%s-%d", room.room, i), c.icon, func() string { return c.title }, false, c.act))
			}
		}
		return core.View{Style: core.Style{Direction: core.Row, Gap: 4, CornerRadius: 24, Padding: core.All(4), Background: core.RGB(0x234059), FlexShrink: core.Shrink(1)}, Children: actions}
	})
	return core.View{TestID: "campus-ribbon", Style: core.Style{FlexShrink: core.NoShrink, Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 14), Gap: 8}, StyleFunc: func() core.Style {
		return core.Style{Height: core.Pt(j.bannerHeight()), Margin: core.Edges{Left: j.guideWidth()}}
	}, Children: []core.Node{
		core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, Style: core.Style{Width: core.Pct(34), MaxWidth: core.Pt(445), MinWidth: core.Pt(0), FlexShrink: core.Shrink(1), CornerRadius: 18, Background: veil, Gap: 4}, StyleFunc: func() core.Style {
			if j.bannerHeight() < 65 {
				return core.Style{Padding: core.Symmetric(3, 12)}
			}
			return core.Style{Padding: core.Symmetric(10, 16)}
		}, Children: []core.Node{
			line(func() string { return d().guide + "   ◆   " + title() }, amber(), 15),
			line(detail, ivory(), 13),
			core.Show{When: func() bool { return j.bannerHeight() >= 110 }, Then: func(*core.Scope) core.Node {
				prompt := line(func() string { return d().prompt(cx) }, mint(), 12)
				prompt.MaxLines = 2
				return prompt
			}},
		}},
		motion.Button{TestID: "campus-guide", LabelFunc: func() string { return d().guide + " · " + locales.CampusTalk(cx) }, Style: core.Style{FlexGrow: 1, Height: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Hover: &core.Style{Opacity: core.Alpha(.9)}}, OnPress: func(core.PressEvent) {
			j.here.Set(d().nav)
			j.stamp(d().room)
			j.setJournal(false)
			j.speaking.Set(0)
		}, Children: []core.Node{
			core.Show{When: func() bool { return j.bannerHeight() >= 110 || j.guideWidth() > 0 }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Background: veil, CornerRadius: 13, Padding: core.Symmetric(4, 10), Margin: core.Edges{Bottom: 6}, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{ui.Icon(lucide.MessageCircle, 14, amber), line(func() string { return locales.CampusTalk(cx) }, ivory(), 12)}}
			}},
		}},
		core.View{Style: core.Style{AlignItems: core.AlignEnd, Gap: 8, Width: core.Pct(34)}, StyleFunc: func() core.Style {
			if j.bannerHeight() < 65 && d().nav != state.NavWorkspace {
				return core.Style{Direction: core.Row, Width: core.Pct(58), JustifyContent: core.JustifyEnd, AlignItems: core.AlignCenter}
			}
			return core.Style{}
		}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter}, Children: []core.Node{
				core.Show{When: func() bool { return j.bannerHeight() > 65 && cx.Env().Window().Width > 1040 }, Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Background: veil, Padding: core.Symmetric(9, 14), CornerRadius: 22}, Children: []core.Node{line(j.progress, mint(), 12)}}
				}},
				core.Show{When: func() bool { return d().nav != state.NavWorkspace }, Then: func(cx *core.Scope) core.Node {
					return orb("desk-tasks", lucide.UsersRound, func() string { return locales.NavWorkspaces(cx) }, 34, false, func() { a.SidebarOpen.Update(func(open bool) bool { return !open }) })
				}},
				j.gearKey("gear-desk", 34), badge("campus-explore", lucide.Compass, func() string { return locales.CampusReturn(cx) }, true, func() { j.here.Set(d().nav); j.speaking.Set(-1); j.setJournal(false) }),
			}},
			actions,
		}},
	}}
}

func (j *journey) companion(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return j.guideWidth() > 0 }, Then: func(cx *core.Scope) core.Node {
		d := func() location { return j.current(false) }
		return motion.Button{TestID: "gear-guide", LabelFunc: func() string { return d().guide + " · " + locales.CampusTalk(cx) },
			Style:     core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), JustifyContent: core.JustifyEnd, Padding: core.All(12)},
			StyleFunc: func() core.Style { return core.Style{Width: core.Pt(j.guideWidth())} },
			OnPress:   func(core.PressEvent) { j.here.Set(d().nav); j.stamp(d().room); j.setJournal(false); j.speaking.Set(0) },
			Children: []core.Node{core.View{Style: core.Style{Gap: 7, Background: veil, Padding: core.All(14), CornerRadius: 16, Borders: core.Edges{Top: 2}, BorderColors: core.EdgeColors{Top: amber()}}, Children: []core.Node{
				ui.Textf(func() string { return "◆   " + d().guide }, 17, ui.Semibold, amber),
				ui.Textf(func() string { return d().prompt(cx) }, 14, ui.Medium, ivory),
				ui.Textf(func() string { return "›   " + locales.CampusTalk(cx) }, 14, ui.Medium, mint),
			}}},
		}
	}}
}
