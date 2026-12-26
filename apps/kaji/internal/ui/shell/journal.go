package shell

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func (j *journey) current() location {
	a := j.app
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
			if tab := botTabLabel(a.Bots.ActiveTab.Get()); tab != nil {
				return b.Name + "  /  " + tab(cx)
			}
		}
		if g := a.Bots.SelectedGroup(); g != nil {
			if tab := botGroupTabLabel(a.Bots.ActiveGroupTab.Get()); tab != nil {
				return g.Name + "  /  " + tab(cx)
			}
		}
	}
	return j.status(d)
}

func botTabLabel(tab state.BotTab) func(*core.Scope) string {
	switch tab {
	case state.BotTabHome:
		return locales.BotsTabHome
	case state.BotTabItems:
		return locales.BotsTabItems
	case state.BotTabMemory:
		return locales.BotsTabMemory
	case state.BotTabAccess:
		return locales.BotsTabAccess
	}
	return nil
}

func botGroupTabLabel(tab state.BotGroupTab) func(*core.Scope) string {
	switch tab {
	case state.BotGroupTabChat:
		return locales.BotsGroupTabChat
	case state.BotGroupTabWork:
		return locales.BotsGroupTabWork
	case state.BotGroupTabMemory:
		return locales.BotsGroupTabMemory
	case state.BotGroupTabSettings:
		return locales.BotsGroupTabSettings
	}
	return nil
}

// Reserve space for the equipped tool before framing the live guide.
func (j *journey) computeGuideWidth() core.Points {
	win := j.cx.Env().Window()
	if win.Height < 650 || j.app.Shell.FocusMode.Get() {
		return 0
	}
	needed := core.Points(780)
	if j.app.HomeShown() {
		needed = 610
	}
	if j.current().nav == state.NavFleet {
		needed = 1080
	}
	if j.app.DesktopTasksShown() || (j.details.Get() && !j.app.HomeShown()) {
		needed += 260
	}
	if j.current().nav == state.NavWorkspace && (j.app.ExplorerOpen.Get() || j.app.SplitPane.Get() != "") {
		needed += 260
	}
	if win.Width < needed+260 {
		return 0
	}
	return min(400, win.Width*.28, win.Width-needed)
}

func (j *journey) guideWidth() core.Points {
	if j.guideWMemo != nil {
		return j.guideWMemo.Get()
	}
	return j.computeGuideWidth()
}

func (j *journey) hasGuide() bool {
	if j.hasGuideMemo != nil {
		return j.hasGuideMemo.Get()
	}
	return j.guideWidth() > 0
}

// The tool belt is outside the document. Switching tools keeps the live workspace and its unsent drafts mounted.
func (j *journey) toolbelt(cx *core.Scope) core.Node {
	a := j.app
	station := func(k state.PaneKind, c choice, art core.Node) core.Node {
		active := func() bool { return a.ActivePane.Get() == k }
		return motion.Button{TestID: "station-" + string(k), Label: c.title, Tooltip: core.Text{Content: c.title}, Selected: active, OnPress: func(core.PressEvent) { c.act() },
			Style: core.Style{FlexBasis: core.Pt(0), FlexGrow: 1, MinWidth: core.Pt(0), MaxWidth: core.Pt(96), AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(4, 1), CornerRadius: 16, BorderWidth: 1, BorderColor: core.Transparent},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: chosen, BorderColor: amber()}
				}
				return core.Style{}
			},
			Children: []core.Node{
				art,
				core.Text{Content: c.title, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold}, StyleFunc: func() core.Style {
					if active() {
						return core.Style{Color: amber()}
					}
					return core.Style{Color: ivory()}
				}},
			},
		}
	}
	var tools []core.Node
	for i, c := range j.orders(place(state.NavWorkspace)) {
		k := shellkit.WorkspacePanes[i]
		tools = append(tools, station(k, c, motion.Miniature("pane-"+string(k), 44, 40)))
	}
	// Only a swarm that paints has a canvas.
	tools = append(tools, core.Show{When: func() bool { return a.CanvasSession() != "" }, Then: func(cx *core.Scope) core.Node {
		icon, label := shellkit.PaneMeta(cx, state.PaneCanvas)
		return station(state.PaneCanvas, choice{label(), icon, func() { a.OpenPane(state.PaneCanvas) }}, core.View{Style: core.Style{Width: core.Pt(44), Height: core.Pt(40), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(icon, 26, mint)}})
	}})
	return core.View{TestID: "atelier-belt", Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 10), FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Margin: core.Edges{Left: j.guideWidth()}} }, Children: tools}
}

// chosen fills what is open or on in the workspace's banner and tool belt, inside a gold rim. Gold as the fill is for the button to press next.
var chosen = core.RGB(0x205461)

// panelSwitch is a round button of the banner that shows or hides a panel.
func panelSwitch(id string, icon func() *core.SVG, name func() string, on bool, flip func()) core.Node {
	color, bg, rim := ivory, core.RGBA(0x102039, .76), ivory()
	if on {
		color, bg, rim = amber, chosen, amber()
	}
	return motion.Button{TestID: id, LabelFunc: name, Tooltip: core.Text{ContentFunc: name}, Selected: func() bool { return on }, OnPress: func(core.PressEvent) { flip() }, Style: core.Style{
		Width: core.Pt(34), Height: core.Pt(34), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 17, BorderWidth: 2, BorderColor: rim, Background: bg, Hover: &core.Style{Opacity: core.Alpha(.82)},
	}, Children: []core.Node{theme.Icon(icon, 15, color)}}
}

func (j *journey) computeBannerHeight() core.Points {
	h := j.cx.Env().Window().Height
	if j.hasGuide() {
		if n := j.current().nav; n != state.NavWorkspace && n != state.NavFleet {
			return 62
		}
		return 86
	}
	if j.current().nav == state.NavWorkspace && h < 650 {
		return 90
	}
	if h < 650 || j.app.Shell.FocusMode.Get() {
		return 56
	}
	return min(160, max(100, h*.16))
}

func (j *journey) bannerHeight() core.Points {
	if j.bannerHMemo != nil {
		return j.bannerHMemo.Get()
	}
	return j.computeBannerHeight()
}

func (j *journey) orders(d location) []choice {
	a, cx := j.app, j.cx
	usage := choice{locales.NavUsage(cx), lucide.ChartColumn, func() { a.UsageOpen.Set(true) }}
	attention := choice{locales.FleetKpiAttention(cx), lucide.Bell, func() { a.Home.ShowFiltered(state.HomeNeedsYou) }}
	switch d.nav {
	case state.NavWorkspace:
		var stations []choice
		for _, k := range shellkit.WorkspacePanes {
			icon, label := shellkit.PaneMeta(cx, k)
			stations = append(stations, choice{label(), icon, func() { a.OpenPane(k) }})
		}
		return stations
	case state.NavFleet:
		return []choice{attention, usage}
	}
	return nil
}

func (j *journey) ribbon(cx *core.Scope) core.Node {
	a := j.app
	d := func() location { return j.current() }
	title := func() string { return d().title(cx) }
	detail := func() string { return j.objective(d()) }
	line := func(f func() string, col core.Color, size core.Points) core.Text {
		return core.Text{ContentFunc: f, MaxLines: 1, Style: core.Style{FontSize: size, Color: col, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)}}
	}
	type ribbonActionsKey struct {
		nav      state.NavSection
		narrow   bool // w < 885
		medium   bool // w < 1100
		sidebar  bool
		explorer bool
		details  bool
		showMsg  bool
		msgOpen  bool
	}
	actionsKey := core.NewMemo(cx, func() ribbonActionsKey {
		w := cx.Env().Window().Width
		nav := d().nav
		k := ribbonActionsKey{
			nav:    nav,
			narrow: w < 885,
			medium: w < 1100,
		}
		if nav == state.NavWorkspace {
			k.sidebar = a.SidebarOpen.Get()
			k.explorer = a.ExplorerOpen.Get()
			k.details = j.details.Get()
			pane := a.ActivePane.Get()
			k.showMsg = pane != state.PaneChat && pane != state.PaneDesign && !k.details
			if k.showMsg {
				k.msgOpen = j.message.Get()
			}
		}
		return k
	})
	actions := core.Dynamic(func(cx *core.Scope) core.Node {
		k := actionsKey.Get()
		if k.narrow && k.nav != state.NavWorkspace {
			return core.View{}
		}
		room := place(k.nav)
		var actions []core.Node
		for i, c := range j.orders(room) {
			if room.nav == state.NavWorkspace {
				toggle := func(id string, icon func() *core.SVG, caption func(*core.Scope) string, on bool, open *core.Signal[bool]) core.Node {
					return panelSwitch("atelier-"+id, icon, func() string { return caption(cx) }, on, func() { open.Update(func(on bool) bool { return !on }) })
				}
				actions = append(actions,
					toggle("tasks", lucide.UsersRound, locales.NavWorkspaces, k.sidebar, a.SidebarOpen),
					toggle("files", lucide.FolderTree, locales.PaneFiles, k.explorer, a.ExplorerOpen),
					toggle("details", lucide.BookOpen, locales.SkyTools, k.details, j.details),
				)
				if k.showMsg {
					actions = append(actions, toggle("message", lucide.MessageCircle, locales.PaneChat, k.msgOpen, j.message))
				}
				break
			} else {
				if i >= 2 || (k.medium && i >= 1) {
					break
				}
				actions = append(actions, badge(fmt.Sprintf("order-%s-%d", room.room, i), c.icon, func() string { return c.title }, false, c.act))
			}
		}
		if len(actions) == 0 {
			return core.View{}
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
			core.Show{When: func() bool { return j.bannerHeight() >= 110 || j.hasGuide() }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Background: veil, CornerRadius: 13, Padding: core.Symmetric(4, 10), Margin: core.Edges{Bottom: 6}, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{theme.Icon(lucide.MessageCircle, 14, amber), line(func() string { return locales.CampusTalk(cx) }, ivory(), 12)}}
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
				j.gearKey("gear-desk", 34), badge("campus-explore", lucide.Compass, func() string { return locales.CampusReturn(cx) }, false, func() { j.here.Set(d().nav); j.speaking.Set(-1); j.setJournal(false) }),
			}},
			actions,
		}},
	}}
}

func (j *journey) companion(cx *core.Scope) core.Node {
	return core.Show{When: j.hasGuide, Then: func(cx *core.Scope) core.Node {
		d := func() location { return j.current() }
		return motion.Button{TestID: "gear-guide", LabelFunc: func() string { return d().guide + " · " + locales.CampusTalk(cx) },
			Style:     core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), JustifyContent: core.JustifyEnd, Padding: core.All(12), Hover: &core.Style{Opacity: core.Alpha(.9)}},
			StyleFunc: func() core.Style { return core.Style{Width: core.Pt(j.guideWidth())} },
			OnPress:   func(core.PressEvent) { j.here.Set(d().nav); j.stamp(d().room); j.setJournal(false); j.speaking.Set(0) },
			Children: []core.Node{core.View{Style: core.Style{Gap: 7, Background: veil, Padding: core.All(14), CornerRadius: 16, Borders: core.Edges{Top: 2}, BorderColors: core.EdgeColors{Top: amber()}}, Children: []core.Node{
				theme.Textf(func() string { return "◆   " + d().guide }, 17, ui.Semibold, amber),
				theme.Textf(func() string { return d().prompt(cx) }, 14, ui.Medium, ivory),
				theme.Textf(func() string { return "›   " + locales.CampusTalk(cx) }, 14, ui.Medium, mint),
			}}},
		}
	}}
}
