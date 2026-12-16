package screens

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

type roomKind int

const (
	roomStage  roomKind = iota // one milestone of the product pipeline
	roomDesk                   // a department that takes assignments outside the pipeline
	roomLobby                  // reception: an overview of every department
	roomLounge                 // resting staff; takes no assignments
)

type studioRoom struct {
	id, name     string
	title, pitch func(*core.Scope) string
	icon         func() *core.SVG
	kind         roomKind
}

func (r studioRoom) assignable() bool { return r.kind == roomStage || r.kind == roomDesk }

var rooms = []studioRoom{
	{"lobby", "Mira", locales.StudioLobby, locales.StudioWelcome, lucide.ConciergeBell, roomLobby},
	{"product", "Mira", locales.StudioProduct, locales.StudioPitch, lucide.NotebookPen, roomStage},
	{"design", "Luna", locales.StudioDesign, locales.StudioSketch, lucide.Palette, roomStage},
	{"engineering", "Ken", locales.StudioEngineering, locales.StudioBuild, lucide.Hammer, roomStage},
	{"launch", "Luna", locales.StudioLaunch, locales.StudioShip, lucide.Rocket, roomStage},
	{"data", "Ken", locales.StudioData, locales.StudioMeasure, lucide.ChartLine, roomDesk},
	{"marketing", "Luna", locales.StudioMarketing, locales.StudioPromote, lucide.Megaphone, roomDesk},
	{"support", "Mira", locales.StudioSupport, locales.StudioHelp, lucide.Headset, roomDesk},
	{"ops", "Ken", locales.StudioOps, locales.StudioRun, lucide.Server, roomDesk},
	{"security", "Luna", locales.StudioSecurity, locales.StudioGuard, lucide.ShieldCheck, roomDesk},
	{"meeting", "Mira", locales.StudioMeeting, locales.StudioAgenda, lucide.Presentation, roomDesk},
	{"lounge", "Ken", locales.StudioLounge, locales.StudioRest, lucide.Coffee, roomLounge},
}

func StudioScreen(cx *core.Scope, app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.ActiveHostID.Get()
		terminal := cx.Env().Idiom() == core.IdiomPhone || cx.Env().Idiom() == core.IdiomTablet
		return core.Untracked(cx, func() core.Node { return studioGame(cx, app, terminal) })
	})
}

func studioPhase(cx *core.Scope, it protocol.BotItem) string {
	if it.Status == protocol.BotItemClosed && it.Studio != nil && it.Studio.Phase == "review" {
		return locales.StudioAccepted(cx)
	}
	if it.Studio == nil {
		return ""
	}
	if it.Status == protocol.BotItemNeedsYou && it.Studio.Phase != "stopped" && it.Studio.Phase != "review" {
		return locales.StudioApprovals(cx)
	}
	if it.Status == protocol.BotItemWaiting || it.Status == protocol.BotItemPlanned {
		return locales.StudioIdle(cx)
	}
	switch it.Studio.Phase {
	case "planning":
		return locales.StudioPlanning(cx)
	case "building":
		return locales.StudioWorking(cx)
	case "reviewing":
		return locales.StudioReviewing(cx)
	case "review":
		return locales.StudioReview(cx)
	}
	return locales.StudioStopped(cx)
}

func StudioTerminal(cx *core.Scope, app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.ActiveHostID.Get()
		return core.Untracked(cx, func() core.Node { return studioGame(cx, app, true) })
	})
}
func studioGame(cx *core.Scope, app *state.AppState, terminal bool) core.Node {
	if !terminal {
		cx.SetSubtreeAppearance(core.AppearanceDark)
		cx.SetTheme(theme.CampusTheme(""))
	}
	game := state.NewStudio(cx, app)
	house := core.NewPersisted(cx, "kaji.studio.floors."+app.ActiveHostID.Get(), officeFloors{}, core.PersistOptions{})
	floorIndex := core.NewSignal(cx, 0)
	shifts := core.NewPersisted(cx, "kaji.studio.shifts."+app.ActiveHostID.Get(), map[string]string{}, core.PersistOptions{})
	pinFloor := func(ws string) {
		if terminal {
			return
		}
		prefs := house.GetUntracked()
		if ws != "" && prefs.Products[1-floorIndex.Get()] == ws {
			floorIndex.Set(1 - floorIndex.Get())
		}
		if prefs.Products[floorIndex.Get()] != ws {
			prefs.Products[floorIndex.Get()] = ws
			if err := house.Set(prefs); err != nil {
				app.NotifyError(err.Error())
			}
		}
	}
	colors := ui.ColorsOf(cx)
	room := core.NewSignal(cx, 0)
	menu := core.NewSignal(cx, false)
	const (
		department = iota
		profile
		directory
		board
		inbox
		executive
		people
	)
	panelMode := core.NewSignal(cx, department)
	departmentView := func() { panelMode.Set(department) }
	openPanel := func(mode int) { panelMode.Set(mode); menu.Set(true) }
	selected := core.NewSignal(cx, 0)
	lead := core.NewSignal(cx, "demo")
	project := core.NewSignal(cx, "")
	type draftKey struct {
		workspace, project, room string
		floor                    int
	}
	drafts := map[draftKey]*core.Signal[string]{}
	seats := core.NewSignal(cx, 2)
	milestone := core.NewSignal(cx, "")
	baseID := core.NewSignal(cx, "")

	currentRoom := func() studioRoom { return rooms[room.Get()] }
	items := core.NewMemoFunc(cx, func() []protocol.BotItem {
		return officeAttention(withStudioFixture(game.Items()), app.Agents.Get(), locales.StudioApprovals(cx))
	}, func(a, b []protocol.BotItem) bool { return false }).Get
	find := func(id string) protocol.BotItem {
		for _, it := range items() {
			if it.ID == id {
				return it
			}
		}
		return protocol.BotItem{}
	}
	current := func() protocol.BotItem { return find(milestone.Get()) }
	// A draft stays with the selected product and department even when an inbox item interrupts it.
	draft := func() *core.Signal[string] {
		key := draftKey{find(baseID.Get()).WorkspaceID, project.Get(), currentRoom().id, floorIndex.Get()}
		if drafts[key] == nil {
			drafts[key] = core.NewSignal(cx, "")
		}
		return drafts[key]
	}
	brief := func() string { return draft().Get() }
	// Looking at a room must not rewind the handoff to the next team.
	latest := func(workspace string) protocol.BotItem {
		var last protocol.BotItem
		for _, it := range items() {
			if workspace != "" && it.WorkspaceID == workspace && (last.ID == "" || it.CreatedAt.After(last.CreatedAt)) {
				last = it
			}
		}
		return last
	}
	scoped := func() []protocol.BotItem {
		base := find(baseID.Get())
		if base.WorkspaceID == "" {
			return nil
		}
		return officeItems(items(), base.WorkspaceID)
	}
	desksForScope := func() map[string]protocol.BotItem { return officeDesks(scoped()) }
	choseRoom := false
	chooseRoom := func(i int) {
		choseRoom = true
		selected.Set(0)
		room.Set(i)
		base := find(baseID.Get())
		last := desksForScope()[rooms[i].id]
		milestone.Set(last.ID)
		if last.ID != "" {
			lead.Set(last.BotID)
			return
		}
		if base.Studio != nil && base.Studio.Provider != "demo" {
			lead.Set(base.BotID)
		} else if base.ID != "" {
			lead.Set("demo")
		}
	}
	show := func(item protocol.BotItem) {
		if item.Studio == nil {
			return
		}
		for i, r := range rooms {
			if item.Studio.Room == r.id {
				room.Set(i)
			}
		}
		departmentView()
		pinFloor(item.WorkspaceID)
		baseID.Set(latest(item.WorkspaceID).ID)
		milestone.Set(item.ID)
		project.Set(item.Studio.ProjectID)
		lead.Set(item.BotID)
		selected.Set(0)
	}
	// Follow new commissions from another client on this computer without
	// interrupting a draft or jumping rooms on ordinary progress events.
	var newest string
	cx.Effect(func() {
		list := items()
		if len(list) == 0 {
			return
		}
		recent := list[0]
		for _, it := range list[1:] {
			if it.CreatedAt.After(recent.CreatedAt) {
				recent = it
			}
		}
		if recent.ID == newest {
			return
		}
		// Opening a dialogue before the host's first snapshot arrives should
		// still restore the current team, unless the player picked another room.
		restore := newest == "" && !choseRoom
		newest = recent.ID
		cx.Untrack(func() {
			if (restore || terminal || (!menu.Get() && recent.WorkspaceID == find(baseID.Get()).WorkspaceID)) && brief() == "" && !game.Busy.Get() {
				if restore && !terminal {
					prefs := house.GetUntracked()
					if saved := latest(prefs.Products[0]); saved.ID != "" {
						recent = saved
					}
				}
				show(recent)
			}
		})
	})
	candidate := func() protocol.Bot {
		if id := lead.Get(); id != "demo" && id != "new" {
			for _, b := range app.Bots.Bots.Get() {
				if b.ID == id {
					return b
				}
			}
			name := id
			if m := current().Studio; m != nil {
				name = m.Lead
			}
			return protocol.Bot{ID: id, Name: name, Paused: true}
		}
		b := protocol.Bot{Name: currentRoom().name, Provider: "demo", Model: "kaji-fast"}
		if lead.Get() == "new" {
			cfg := app.Home.Config.Get()
			b.Provider = cfg.Provider
			b.Model = cfg.Model
		}
		return b
	}
	xp := func() int {
		total := 0
		for _, it := range items() {
			if it.Status == protocol.BotItemClosed && it.Studio.Phase == "review" {
				total += 100 + 25*len(it.Studio.Hires)
			}
		}
		return total
	}
	progress := func() []bool {
		accepted := make([]bool, len(rooms))
		ws := find(baseID.Get()).WorkspaceID
		for _, it := range items() {
			if ws != "" && it.WorkspaceID == ws && it.Status == protocol.BotItemClosed && it.Studio.Phase == "review" {
				for i, r := range rooms {
					if r.id == it.Studio.Room {
						accepted[i] = true
					}
				}
			}
		}
		return accepted
	}
	roster := func() []protocol.Bot { return withStudioFixtureBots(app.Bots.SortedBots()) }
	resting := func() []protocol.Bot {
		claimed := map[string]bool{}
		for _, it := range officeQueue(officeItems(items(), "")) {
			claimed[it.BotID] = true
		}
		for _, it := range desksForScope() {
			claimed[it.BotID] = true
		}
		var idle []protocol.Bot
		for _, b := range roster() {
			if !claimed[b.ID] {
				idle = append(idle, b)
			}
		}
		return idle
	}
	crews := crewMemo(cx, scoped, resting, project.Get, func(r studioRoom) string { return r.title(cx) })
	present := core.NewMemoFunc(cx, func() *[12]studio.Crew {
		return officeAttendance(crews.Get(), shifts.Get())
	}, func(a, b *[12]studio.Crew) bool { return *a == *b })
	crewOf := func(i int) studio.Crew { return present.Get()[i] }
	floor := core.NewMemo(cx, func() studio.Floor {
		c := crewOf(room.Get())
		focus := selected.Get()
		if menu.Get() && panelMode.Get() == profile {
			key := current().StudioEmployeeID(focus)
			if key != "" {
				focus = slices.Index(c.Employees[:], key)
			}
		}
		done := progress()
		f := studio.Floor{Product: find(baseID.Get()).WorkspaceID, Evening: house.Get().Evening[floorIndex.Get()], Upper: floorIndex.Get() == 1, Room: c.Room, Selected: max(0, focus), Active: c.Active, Names: c.Names, Menu: menu.Get(), Closeup: menu.Get() && panelMode.Get() == profile && focus >= 0, Office: true, Crews: present.Get(), Explore: true, Board: fmt.Sprintf("%s  %d/4", locales.StudioBoard(cx), acceptedStages(done)), Executive: locales.StudioCEO(cx)}
		stage := 0
		for i, r := range rooms {
			if r.kind == roomStage {
				f.Accepted[stage] = done[i]
				stage++
			}
		}
		if c.Headcount() == 0 && currentRoom().assignable() && current().ID == "" && candidate().ID == "" {
			f.Names[0] = candidate().Name
		}
		return f
	}).Get
	projectName := func() string {
		if project.Get() == "" {
			return locales.StudioPractice(cx)
		}
		for _, p := range app.Projects.Get() {
			if p.ID == project.Get() {
				return p.Name
			}
		}
		return project.Get()
	}
	dispatch := func() {
		b := candidate()
		if b.Paused || strings.TrimSpace(brief()) == "" {
			return
		}
		off := false
		starter := protocol.BotCreateRequest{Name: b.Name, Purpose: currentRoom().title(cx), Provider: b.Provider, Model: b.Model, PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff}
		order := protocol.StudioOrder{Room: currentRoom().id, ProjectID: project.Get(), BotID: b.ID, Seats: seats.Get(), Brief: brief(), ContinueFrom: latest(find(baseID.Get()).WorkspaceID).ID}
		submitted := draft()
		game.Dispatch(order, starter, func(it protocol.BotItem) {
			if submitted.Get() == order.Brief {
				submitted.Set("")
			}
			if submitted == draft() {
				show(it)
			}
		})
	}
	white := func() core.Color { return core.RGB(0xfff9ee) }
	gold := func() core.Color { return core.RGB(0xffdc89) }
	midnight := func() core.Color { return core.RGB(0x152742) }
	glass := core.RGBA(0x10223f, .86)
	var tabs []core.Node
	// Keep room navigation in the desktop map and the phone console.
	basis := core.Pct(46)
	if terminal {
		basis = core.Pct(30)
	}
	for i, r := range rooms {
		tabs = append(tabs, motion.Button{TestID: "studio-room-" + r.id, Selected: func() bool { return room.Get() == i }, LabelFunc: func() string { return r.title(cx) },
			OnPress: func(core.PressEvent) {
				chooseRoom(i)
				if !terminal {
					openPanel(department)
				}
			}, Style: core.Style{FlexGrow: 1, FlexBasis: basis, MinWidth: core.Pt(0), Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 4), Gap: 5, CornerRadius: 22},
			StyleFunc: func() core.Style {
				if room.Get() == i {
					return core.Style{Background: core.RGBA(0x6989ad, .61)}
				}
				return core.Style{}
			},
			Children: []core.Node{ui.Icon(r.icon, 14, gold), ui.Textf(func() string {
				if progress()[i] {
					return "✓ " + r.title(cx)
				}
				return r.title(cx)
			}, 12, ui.Medium, white),
				core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Background: crewOf(i).Dot()} }},
				core.Show{When: func() bool { return crewOf(i).Headcount() > 0 }, Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string { return fmt.Sprint(crewOf(i).Headcount()) }, 11, ui.Medium, func() core.Color { return core.RGBA(0xfff9ee, .7) })
				}},
			}})
	}
	row := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}
	small := func(id string, icon func() *core.SVG, title func() string, press func()) core.Node {
		return motion.Action{TestID: id, Icon: icon, TextFunc: title, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: press}
	}
	picker := func(id string, icon func() *core.SVG, label func() string, items []core.Node) core.Node {
		open := core.NewSignal(cx, false)
		return motion.Menu{TestID: id, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, LabelFunc: label,
			Trigger: ui.Button{Icon: icon, TextFunc: label, Variant: ui.ButtonOutline, Size: ui.SizeSmall}, Children: items}
	}
	newLead := func(id string) { choseRoom = true; lead.Set(id); selected.Set(0); milestone.Set("") }
	botPicker := picker("studio-lead", lucide.UsersRound, func() string { return candidate().Name + " · " + candidate().Provider }, []core.Node{
		motion.MenuItem{TestID: "studio-demo", Icon: lucide.Gamepad2, TextFunc: func() string { return currentRoom().name + " · " + locales.StudioDemo(cx) }, OnSelect: func() { newLead("demo") }},
		motion.MenuItem{TestID: "studio-new-lead", Icon: lucide.Plus, TextFunc: func() string { return locales.StudioHire(cx) + " · " + app.Home.Config.Get().Provider }, OnSelect: func() { newLead("new") }},
		core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
			return motion.MenuItem{TestID: "studio-bot-" + b().ID, Icon: lucide.Bot, TextFunc: func() string { return b().Name + " · " + b().Provider }, Disabled: func() bool { return b().Paused }, OnSelect: func() { newLead(b().ID) }}
		}),
	})
	fresh := func(id string) {
		choseRoom = true
		pinFloor("")
		lead.Set("demo")
		project.Set(id)
		baseID.Set("")
		milestone.Set("")
		selected.Set(0)
	}
	projectPicker := picker("studio-project", lucide.FolderOpen, projectName, []core.Node{
		motion.MenuItem{TestID: "studio-practice", TextFunc: func() string { return locales.StudioPractice(cx) }, OnSelect: func() { fresh("") }},
		core.Each(app.Projects.Get, func(p protocol.Project) string { return p.ID }, func(cx *core.Scope, p func() protocol.Project, _ func() int) core.Node {
			return motion.MenuItem{TestID: "studio-project-" + p().ID, TextFunc: func() string { return p().Name + " · " + p().Path }, OnSelect: func() { fresh(p().ID) }}
		}),
	})
	history := core.View{TestID: "studio-history", Style: core.Style{Gap: 8}, Children: []core.Node{
		ui.Textf(func() string { return locales.StudioHistory(cx) }, 15, ui.Medium, colors.Text),
		core.Show{When: func() bool { return len(items()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return ui.Textf(func() string { return locales.StudioEmpty(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Each(func() []protocol.BotItem { return officeItems(items(), "") }, func(it protocol.BotItem) string { return it.ID }, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
			return motion.Button{TestID: "studio-item-" + item().ID, OnPress: func(core.PressEvent) { choseRoom = true; show(item()) }, LabelFunc: func() string { return item().Title },
				Style: core.Style{Padding: core.All(10), Gap: 4, CornerRadius: 8}, StyleFunc: func() core.Style {
					if milestone.Get() == item().ID {
						return core.Style{Background: ui.Alpha(colors.Accent(), 0.1)}
					}
					return core.Style{Background: colors.Inset()}
				},
				Children: []core.Node{core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 2, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium}, StyleFunc: ui.Colored(colors.Text)},
					ui.Textf(func() string { return item().Studio.Lead + " · " + studioPhase(cx, item()) }, 12, ui.Regular, colors.Muted)}}
		}),
	}}
	desk := core.Dynamic(func(cx *core.Scope) core.Node {
		it := current()
		m := it.Studio
		idx := selected.Get()
		if m == nil {
			return core.View{Style: core.Style{Gap: 5}, Children: []core.Node{
				ui.Textf(func() string { return candidate().Name + " · " + currentRoom().title(cx) }, 15, ui.Medium, colors.Accent),
				ui.Textf(func() string { return currentRoom().pitch(cx) }, 14, ui.Regular, colors.Text),
				core.Show{When: func() bool { return candidate().ID != "" }, Then: func(cx *core.Scope) core.Node {
					return small("studio-bot-chat", lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() { app.Bots.SelectBot(candidate().ID) })
				}},
			}}
		}
		actor, agentID, report := m.Lead, it.AgentID, it.Summary
		if idx > 0 && idx <= len(m.Hires) {
			h := m.Hires[idx-1]
			actor, agentID, report = h.Role, h.AgentID, strings.TrimSpace(h.Task+"\n"+h.Report)
		}
		var team, actions []core.Node
		names := [4]string{m.Lead}
		for j, h := range m.Hires[:min(3, len(m.Hires))] {
			if h.AgentID != "" {
				names[j+1] = h.Role
			}
		}
		for i, name := range names {
			if name == "" {
				continue
			}
			team = append(team, small(fmt.Sprintf("studio-npc-%d", i), lucide.Bot, func() string { return name }, func() {
				selected.Set(i)
				if !terminal {
					openPanel(profile)
				}
			}))
		}
		actions = append(actions, small("studio-talk", lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() {
			if !app.OpenAgent(agentID) {
				app.OpenWorkspacePane(it.WorkspaceID, state.PaneChat)
				app.SelectAgent(agentID)
			}
		}), small("studio-diff", lucide.GitBranch, func() string { return locales.PaneDiff(cx) }, func() { app.OpenWorkspacePane(it.WorkspaceID, state.PaneDiff) }))
		if agentID == "" {
			actions = actions[1:]
		}
		if !terminal && it.Status == protocol.BotItemClosed && panelMode.Get() == profile {
			identity := it.StudioEmployeeID(idx)
			if identity != "" {
				actions = append(actions, small("studio-shift", lucide.Coffee, func() string {
					if shifts.Get()[identity] == it.ID {
						return locales.StudioResumeShift(cx)
					}
					return locales.StudioEndShift(cx)
				}, func() {
					next := map[string]string{}
					for id, job := range shifts.GetUntracked() {
						if id != identity {
							next[id] = job
						}
					}
					if shifts.GetUntracked()[identity] != it.ID {
						next[identity] = it.ID
					}
					if err := shifts.Set(next); err != nil {
						app.NotifyError(err.Error())
					}
				}))
			}
		}
		if m.Phase == "stopped" {
			actions = append(actions, small("studio-retry", lucide.NotebookPen, func() string { return locales.StudioRetry(cx) }, func() {
				departmentView()
				if brief() == "" {
					draft().Set(it.Title)
				}
			}))
		}
		if m.ActiveID != "" {
			actions = append(actions, small("studio-stop", lucide.Square, func() string { return locales.StudioStop(cx) }, func() { app.Bots.StopAgent(m.ActiveID) }))
		}
		if m.Phase == "review" && it.Status == protocol.BotItemNeedsYou {
			actions = append(actions, motion.Action{TestID: "studio-accept", Icon: lucide.CheckCheck, Size: ui.SizeSmall, TextFunc: func() string { return fmt.Sprintf("%s  +%d XP", locales.StudioAccept(cx), 100+len(m.Hires)*25) }, OnPress: func() { game.Accept(it) }})
		}
		return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
			core.View{Style: row, Children: team},
			ui.Textf(func() string { return it.Title }, 15, ui.Semibold, colors.Text),
			ui.Textf(func() string {
				if it.Status == protocol.BotItemClosed && shifts.Get()[it.StudioEmployeeID(idx)] == it.ID {
					return actor + " · " + locales.StudioOffDuty(cx)
				}
				if m.ActiveID != "" && agentID != m.ActiveID {
					return actor + " · " + locales.StudioIdle(cx)
				}
				return actor + " · " + studioPhase(cx, it)
			}, 14, ui.Medium, colors.Accent),
			core.Text{Content: nonEmptyStr(it.WaitReason, nonEmptyStr(report, it.Title)), MaxLines: 20, Style: core.Style{FontSize: 13}, StyleFunc: ui.Colored(colors.Text)},
			core.View{Style: row, Children: actions},
		}}
	})
	var limits []core.Node
	for i := 1; i <= 3; i++ {
		n := i
		limits = append(limits, motion.MenuItem{TestID: fmt.Sprintf("studio-limit-%d", n), Text: fmt.Sprint(n), OnSelect: func() { seats.Set(n) }})
	}
	pipeline := func() bool {
		done := progress()
		for i, r := range rooms {
			if r.kind == roomStage && !done[i] {
				return false
			}
		}
		return true
	}
	lounge := core.View{TestID: "studio-lounge", Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: []core.Node{
		ui.Textf(func() string { return currentRoom().pitch(cx) }, 14, ui.Regular, colors.Text),
		core.Show{When: func() bool { return len(resting()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return ui.Textf(func() string { return locales.StudioNoStaff(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Each(resting, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
			return core.View{Style: row, Children: []core.Node{
				ui.Icon(lucide.Bot, 15, colors.Accent),
				core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{ui.Textf(func() string {
					return b().Name + " · " + locales.StudioResting(cx)
				}, 13, ui.Medium, colors.Text)}},
				small("studio-lounge-"+b().ID, lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() { app.Bots.SelectBot(b().ID) }),
			}}
		}),
	}}
	work := core.View{Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Show{When: pipeline, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "studio-trophy", Style: row, Children: []core.Node{ui.Icon(lucide.Trophy, 18, colors.Accent), ui.Textf(func() string { return locales.StudioTrophy(cx) }, 14, ui.Medium, colors.Text)}}
		}},
		desk,
		core.View{Style: row, Children: []core.Node{botPicker, projectPicker, picker("studio-seats", lucide.Users, func() string { return fmt.Sprintf("%s · %d", locales.StudioSeats(cx), seats.Get()) }, limits),
			core.Show{When: func() bool { return lead.Get() == "new" }, Then: func(cx *core.Scope) core.Node { return homeConfigMenu(cx, app) }},
		}},
		ui.Textf(func() string {
			info := locales.StudioReal(cx)
			if candidate().Provider == "demo" {
				info = locales.StudioDemo(cx)
			}
			if candidate().ID == "" {
				info = locales.StudioHire(cx) + " · " + info
			}
			if baseID.Get() != "" {
				return info + " · " + locales.StudioContinue(cx)
			}
			if slices.ContainsFunc(app.Projects.Get(), func(p protocol.Project) bool { return p.ID == project.Get() && p.IsGitRepo }) {
				return info + " · " + locales.StudioTree(cx)
			}
			if project.Get() != "" {
				return info + " · " + locales.StudioFolder(cx)
			}
			return info
		}, 12, ui.Regular, colors.Muted),
		motion.Input{TestID: "studio-brief", Value: brief, OnChange: func(v string) { draft().Set(v) }, LabelFunc: func() string { return locales.StudioBrief(cx) }, PlaceholderFunc: func() string { return locales.StudioBrief(cx) }},
		core.View{Style: row, Children: []core.Node{
			motion.Action{TestID: "studio-assign", Icon: lucide.Send, Busy: game.Busy.Get, TextFunc: func() string { return locales.StudioAssign(cx) }, OnPress: dispatch,
				Disabled: func() bool {
					return !game.Ready.Get() || candidate().Paused || strings.TrimSpace(brief()) == "" || slices.ContainsFunc(scoped(), func(it protocol.BotItem) bool {
						return it.Status == protocol.BotItemInProgress || it.Studio.ActiveID != ""
					})
				}},
			small("studio-reset", lucide.Plus, func() string { return locales.StudioNew(cx) }, func() { fresh(project.Get()) }),
		}},
	}}
	// Reception lists the newest assignment of every department and walks to it.
	var desks []core.Node
	for i, r := range rooms {
		if !r.assignable() {
			continue
		}
		desks = append(desks, core.View{Style: row, Children: []core.Node{
			ui.Icon(r.icon, 15, colors.Accent),
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
				ui.Textf(func() string { return r.title(cx) }, 13, ui.Medium, colors.Text),
				core.Text{ContentFunc: func() string {
					last := desksForScope()[r.id]
					if last.ID == "" {
						return locales.StudioNoWork(cx)
					}
					return last.Title + " · " + studioPhase(cx, last)
				}, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Muted)},
			}},
			small("studio-go-"+r.id, lucide.ArrowRight, func() string { return locales.StudioGo(cx) }, func() { chooseRoom(i); openPanel(department) }),
		}})
	}
	lobby := core.View{TestID: "studio-lobby", Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: append([]core.Node{
		ui.Textf(func() string { return locales.StudioWelcome(cx) }, 14, ui.Regular, colors.Text),
	}, desks...)}
	controls := core.Dynamic(func(*core.Scope) core.Node {
		switch currentRoom().kind {
		case roomLobby:
			return lobby
		case roomLounge:
			return lounge
		}
		return work
	})
	// Phones operate the selected daemon directly. Never mount a GPU view,
	// movement controls or a local game loop on the remote console.
	if terminal {
		return core.View{TestID: "studio-terminal", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			screenHeader(cx, app, lucide.Radio, func() string { return locales.StudioRemote(cx) }, motion.IconButton{TestID: "studio-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: game.Refresh}),
			core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.All(16), Gap: 16}, Children: []core.Node{
					core.View{Style: core.Style{Gap: 8, Padding: core.All(14), CornerRadius: 16}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
						core.View{Style: row, Children: []core.Node{ui.Icon(lucide.Monitor, 18, colors.Accent), ui.Textf(func() string { return locales.HomeHost(cx) }, 13, ui.Medium, colors.Text), homeHostMenu(cx, app)}},
						ui.Textf(func() string {
							if app.ConnStatus.Get() != "connected" {
								return locales.DaemonNotConnected(cx)
							}
							return locales.StudioOnHost(cx)
						}, 12, ui.Regular, colors.Muted),
					}},
					core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4, Background: midnight(), Padding: core.All(4), CornerRadius: 22}, Children: tabs},
					controls, history,
				}},
			}},
		}}
	}
	open := func(i int) {
		switch i {
		case studio.ToggleAtlas:
			openPanel(directory)
		case studio.ProjectBoard:
			openPanel(board)
		case studio.CEOOffice:
			openPanel(executive)
		case studio.Department:
			openPanel(department)
		default:
			selected.Set(i)
			if currentRoom().kind == roomLounge {
				if i >= 0 && i < 4 && crewOf(room.Get()).Keys[i] != "" {
					app.Bots.SelectBot(crewOf(room.Get()).Keys[i])
					return
				}
			}
			if it := desksForScope()[currentRoom().id]; it.Studio != nil && i >= 0 && i < 4 && crewOf(room.Get()).Names[i] != "" {
				show(it)
				selected.Set(i)
				openPanel(profile)
			} else {
				openPanel(department)
			}
		}
	}
	pending := func() []protocol.BotItem {
		list := officeQueue(officeItems(items(), ""))
		slices.SortStableFunc(list, func(a, b protocol.BotItem) int {
			rank := func(it protocol.BotItem) int {
				switch officePriority(it) {
				case 2:
					return 0
				case 3:
					return 1
				case 4:
					return 2
				}
				return 3
			}
			return rank(a) - rank(b)
		})
		return list
	}
	total := func() officeSummary { return summarizeOffice(items(), roster(), time.Now()) }
	queue := core.View{TestID: "studio-inbox", Style: core.Style{Gap: 8}, Children: []core.Node{
		ui.Textf(func() string { return locales.StudioAll(cx) }, 13, ui.Medium, colors.Muted),
		core.Show{When: func() bool { return len(pending()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return ui.Textf(func() string { return locales.StudioClear(cx) }, 14, ui.Medium, colors.Text)
		}},
		core.Each(pending, func(it protocol.BotItem) string { return it.ID }, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
			return motion.Button{TestID: "studio-pending-" + item().ID, OnPress: func(core.PressEvent) {
				choseRoom = true
				show(item())
				if m := item().Studio; m.ActiveID != "" {
					for i, h := range m.Hires {
						if h.AgentID == m.ActiveID {
							selected.Set(i + 1)
						}
					}
				}
			}, LabelFunc: func() string { return item().Title }, Style: core.Style{Padding: core.All(12), Gap: 6, CornerRadius: 12}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
				ui.Textf(func() string {
					it := item()
					line := it.Studio.Lead
					for _, r := range rooms {
						if r.id == it.Studio.Room {
							line = r.title(cx) + " · " + line
						}
					}
					return line + " · " + studioPhase(cx, it)
				}, 13, ui.Semibold, func() core.Color {
					if item().Studio.Phase == "stopped" {
						return core.RGB(0xff918a)
					}
					if officePriority(item()) == 3 {
						return gold()
					}
					return colors.Accent()
				}),
				core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 2, Style: core.Style{FontSize: 14}, StyleFunc: ui.Colored(colors.Text)},
				core.Show{When: func() bool { return item().WaitReason != "" }, Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string { return item().WaitReason }, 12, ui.Regular, colors.Muted)
				}},
			}}
		}),
	}}
	stacked := func(nodes ...core.Node) core.Node { return core.View{Style: core.Style{Gap: 14}, Children: nodes} }
	mapView := core.View{TestID: "studio-directory", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: tabs}
	suite := core.View{Style: row, Children: []core.Node{
		small("studio-decor", lucide.Palette, func() string {
			mode := locales.StudioDay(cx)
			if house.Get().Evening[floorIndex.Get()] {
				mode = locales.StudioNight(cx)
			}
			return locales.StudioStyle(cx) + " · " + mode
		}, func() {
			prefs := house.GetUntracked()
			prefs.Evening[floorIndex.Get()] = !prefs.Evening[floorIndex.Get()]
			if err := house.Set(prefs); err != nil {
				app.NotifyError(err.Error())
			}
		}),
		motion.Action{TestID: "studio-elevator", Size: ui.SizeSmall, Variant: ui.ButtonOutline, Icon: lucide.ArrowRight, Disabled: func() bool { return (floorIndex.Get() == 0 && xp() < 300) || brief() != "" || game.Busy.Get() }, TextFunc: func() string {
			if floorIndex.Get() == 1 {
				return locales.StudioGround(cx)
			}
			if xp() < 300 {
				return locales.StudioAnnex(cx) + " · 300 XP"
			}
			return locales.StudioAnnex(cx)
		}, OnPress: func() {
			next := 1 - floorIndex.Get()
			ws := house.GetUntracked().Products[next]
			floorIndex.Set(next)
			choseRoom = true
			if it := latest(ws); it.ID != "" {
				show(it)
			} else {
				fresh("")
				chooseRoom(1)
			}
			menu.Set(false)
		}},
	}}
	peopleView := core.Dynamic(func(cx *core.Scope) core.Node {
		var links []core.Node
		for _, person := range officeRoster(items(), roster()) {
			it := person.item
			if it.Studio == nil {
				links = append(links, small("studio-person-"+person.key, lucide.Bot, func() string { return person.name + " · " + locales.StudioResting(cx) }, func() { app.Bots.SelectBot(person.key) }))
				continue
			}
			links = append(links, small("studio-person-"+person.key, lucide.Bot, func() string {
				status := studioPhase(cx, it)
				if it.Status == protocol.BotItemClosed {
					status = locales.StudioIdle(cx)
					if shifts.Get()[person.key] == it.ID {
						status = locales.StudioOffDuty(cx)
					}
				}
				for _, r := range rooms {
					if r.id == it.Studio.Room {
						return person.name + " · " + r.title(cx) + " · " + status
					}
				}
				return person.name + " · " + status
			}, func() { choseRoom = true; show(it); selected.Set(person.seat); openPanel(profile) }))
		}
		if len(links) == 0 {
			return ui.Textf(func() string { return locales.StudioNoStaff(cx) }, 14, ui.Medium, colors.Muted)
		}
		return core.View{TestID: "studio-roster", Style: core.Style{Gap: 10}, Children: links}
	})
	dashboard := stacked(
		suite,
		small("studio-people", lucide.Users, func() string { return locales.StudioTeam(cx) + " · " + fmt.Sprint(total().staff) }, func() { openPanel(people) }),
		ui.Textf(func() string {
			return projectName() + " · " + locales.StudioProgress(cx) + "  " + fmt.Sprint(acceptedStages(progress())) + "/4"
		}, 15, ui.Semibold, colors.Text),
		ui.Textf(func() string { return fmt.Sprintf("CEO   Lv.%d   ·   %d XP", 1+xp()/300, xp()) }, 13, ui.Medium, gold),
		ui.Textf(func() string {
			v := total()
			cost := "—"
			if v.cost > 0 {
				cost = fmt.Sprintf("%.4f", v.cost)
			}
			return locales.StudioDaily(cx) + "  " + cost
		}, 13, ui.Medium, colors.Muted),
		queue)
	employeeHistory := core.Dynamic(func(cx *core.Scope) core.Node {
		it := current()
		key := it.StudioEmployeeID(selected.Get())
		var nodes []core.Node
		for _, old := range officeItems(items(), "") {
			if old.ID == it.ID || key == "" {
				continue
			}
			for seat := 0; seat <= len(old.Studio.Hires); seat++ {
				if old.StudioEmployeeID(seat) != key {
					continue
				}
				nodes = append(nodes, small("studio-past-"+old.ID, lucide.NotebookPen, func() string { return old.Title }, func() { show(old); selected.Set(seat); openPanel(profile) }))
				break
			}
		}
		return stacked(nodes...)
	})
	contents := core.Dynamic(func(cx *core.Scope) core.Node {
		switch panelMode.Get() {
		case directory:
			return mapView
		case board:
			return stacked(ui.Textf(func() string { return projectName() + " · " + fmt.Sprint(acceptedStages(progress())) + "/4" }, 15, ui.Semibold, gold), lobby, history)
		case inbox:
			return queue
		case people:
			return peopleView
		case executive:
			return dashboard
		case profile:
			return stacked(desk, small("studio-back-dept", lucide.ArrowRight, func() string { return locales.StudioDepartment(cx) }, departmentView), employeeHistory)
		}
		if currentRoom().assignable() {
			return stacked(controls, core.Dynamic(func(cx *core.Scope) core.Node {
				var links []core.Node
				for _, old := range scoped() {
					if old.Studio.Room != currentRoom().id || old.ID == milestone.Get() {
						continue
					}
					if len(links) == 0 {
						links = append(links, ui.Textf(func() string { return locales.StudioRoomHistory(cx) }, 13, ui.Semibold, colors.Muted))
					}
					links = append(links, small("studio-room-item-"+old.ID, lucide.NotebookPen, func() string { return old.Title + " · " + studioPhase(cx, old) }, func() { show(old) }))
				}
				return stacked(links...)
			}))
		}
		return controls
	})
	panelTitle := func() string {
		switch panelMode.Get() {
		case directory:
			return locales.StudioMap(cx)
		case board:
			return locales.StudioBoard(cx)
		case inbox:
			return locales.StudioInbox(cx)
		case people:
			return locales.StudioStaff(cx)
		case executive:
			return locales.StudioCEO(cx)
		case profile:
			return currentRoom().title(cx) + " · " + locales.StudioProfile(cx)
		}
		return currentRoom().title(cx)
	}

	below := func() core.Points { return max(15, cx.Env().TitleBar().Top+4) + 56 }
	panel := core.Show{When: menu.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "studio-dialog", StyleFunc: func() core.Style { return core.Style{Top: core.Pt(below())} }, Style: core.Style{Position: core.Absolute, Right: core.Pt(20), Bottom: core.Pt(25), Width: core.Pct(54), MaxWidth: core.Pt(486), Padding: core.All(19), CornerRadius: 21, Gap: 12, Overflow: core.Hidden, Background: core.RGBA(0x101e35, .92), Borders: core.Edges{Top: 2}, BorderColors: core.EdgeColors{Top: gold()}}, Children: []core.Node{
			core.View{Style: row, Children: []core.Node{
				ui.Icon(lucide.Sparkles, 18, gold),
				ui.Textf(panelTitle, 17, ui.Semibold, gold),
				core.View{Style: core.Style{FlexGrow: 1}},
				motion.IconButton{TestID: "studio-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: game.Refresh},
				motion.IconButton{TestID: "studio-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() { menu.Set(false) }},
			}},
			core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{core.View{Style: core.Style{Gap: 20}, Children: []core.Node{contents}}}},
		}}
	}}
	hud := core.Show{When: func() bool { return !menu.Get() }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Position: core.Absolute, Bottom: core.Pt(20), Left: core.Pt(16), Right: core.Pt(16), AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
			motion.Button{TestID: "studio-interact", LabelFunc: func() string { return locales.StudioTalk(cx) }, OnPress: func(core.PressEvent) { openPanel(department) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(13, 24), Background: gold(), CornerRadius: 28}, Children: []core.Node{
				ui.Icon(lucide.MessageCircle, 18, midnight),
				ui.Textf(func() string {
					line := currentRoom().title(cx)
					if it := current(); it.Studio != nil {
						return line + "   ·   " + studioPhase(cx, it)
					}
					return line
				}, 15, ui.Medium, midnight),
			}},
			core.View{Style: core.Style{Background: glass, Padding: core.Symmetric(7, 13), CornerRadius: 18}, Children: []core.Node{
				ui.Textf(func() string { return locales.StudioHint(cx) }, 12, ui.Medium, white),
			}},
		}}
	}}
	return core.View{TestID: "studio-surface", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Overflow: core.Hidden, Background: colors.Background()}, Children: []core.Node{
		core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Overflow: core.Hidden}, Children: []core.Node{
			studio.View(cx, floor, open, func(id string) {
				if i := slices.IndexFunc(rooms, func(r studioRoom) bool { return r.id == id }); i >= 0 {
					chooseRoom(i)
				}
			}),
			core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(14), Right: core.Pt(116), AlignItems: core.AlignStart}, StyleFunc: func() core.Style { return core.Style{Top: core.Pt(max(15, cx.Env().TitleBar().Top+4))} }, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 5, Padding: core.All(5), CornerRadius: 19, Background: glass}, Children: []core.Node{
					small("studio-company", lucide.Crown, func() string {
						if floorIndex.Get() == 1 {
							return locales.StudioAnnex(cx)
						}
						return locales.StudioOffice(cx)
					}, func() { openPanel(executive) }),
					small("studio-board", lucide.NotebookPen, func() string { return projectName() }, func() { openPanel(board) }),
					small("studio-alerts", lucide.ConciergeBell, func() string {
						v := total()
						if cx.Env().Window().Width < 860 {
							return fmt.Sprintf("%s %d", locales.StudioInbox(cx), v.decisions+v.blocked)
						}
						return fmt.Sprintf("%s %d   ·   %s %d   ·   %s %d   ·   %s %d", locales.StudioRunning(cx), v.running, locales.StudioApprovals(cx), v.decisions, locales.StudioIssues(cx), v.blocked, locales.StudioStaff(cx), v.staff)
					}, func() { openPanel(inbox) }),
					small("studio-map", lucide.Map, func() string { return locales.StudioMap(cx) }, func() { openPanel(directory) }),
				}},
			}},
			hud, panel,
		}},
	}}
}

// crewMemo keeps the office crews of every room. Crews compare by value, so an item update that changes nobody's seat or status leaves the floor untouched.
func crewMemo(cx *core.Scope, items func() []protocol.BotItem, resting func() []protocol.Bot, project func() string, title func(studioRoom) string) *core.Memo[*[12]studio.Crew] {
	return core.NewMemoFunc(cx, func() *[12]studio.Crew { return studioCrews(items(), resting(), project(), title) }, func(a, b *[12]studio.Crew) bool { return *a == *b })
}

// A workspace is one product. An empty selection is the host-wide view.
func officeItems(items []protocol.BotItem, workspace string) []protocol.BotItem {
	out := make([]protocol.BotItem, 0, len(items))
	for _, it := range items {
		if it.Studio != nil && (workspace == "" || it.WorkspaceID == workspace) {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.BotItem) int {
		if n := b.CreatedAt.Compare(a.CreatedAt); n != 0 {
			return n
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out
}

func officePriority(it protocol.BotItem) int {
	if it.Studio == nil {
		return -1
	}
	if it.Status == protocol.BotItemClosed {
		return 0
	}
	if it.Studio.Phase == "stopped" {
		return 2
	}
	if it.Status == protocol.BotItemInProgress {
		return 4
	}

	if it.Status == protocol.BotItemNeedsYou || it.Studio.Phase == "review" {
		return 3
	}
	return 1
}

// A retry replaces the failed attempt on the floor, while history keeps both.
func officeQueue(list []protocol.BotItem) []protocol.BotItem {
	replaced := map[string]bool{}
	for _, it := range list {
		if it.Studio.Previous != "" {
			replaced[it.Studio.Previous] = true
		}
	}
	out := make([]protocol.BotItem, 0, len(list))
	for _, it := range list {
		if officePriority(it) > 0 && !(replaced[it.ID] && it.Studio.Phase == "stopped") {
			out = append(out, it)
		}
	}
	return out
}

func officeDesks(list []protocol.BotItem) map[string]protocol.BotItem {
	desks := map[string]protocol.BotItem{}
	for _, it := range officeQueue(list) {
		room := it.Studio.Room
		if officePriority(it) > officePriority(desks[room]) {
			desks[room] = it
		}
	}
	for _, it := range list {
		if _, ok := desks[it.Studio.Room]; !ok && it.Status == protocol.BotItemClosed {
			desks[it.Studio.Room] = it
		}
	}
	return desks
}

func studioCrews(items []protocol.BotItem, resting []protocol.Bot, project string, title func(studioRoom) string) *[12]studio.Crew {
	var crews [12]studio.Crew
	list := officeItems(items, "")
	if project != "" {
		list = slices.DeleteFunc(list, func(it protocol.BotItem) bool { return it.Studio.ProjectID != project })
	}
	newest := officeDesks(list)
	owner := map[string]string{}
	// A transfer changes a person's desk, never their history or the owner of an old report.
	for _, it := range list {
		room := it.Studio.Room
		if newest[room].ID != it.ID {
			continue
		}
		for n := 0; n <= min(len(it.Studio.Hires), 3); n++ {
			if n > 0 && it.Studio.Hires[n-1].AgentID == "" {
				continue
			}
			id := it.StudioEmployeeID(n)
			if id != "" && officePriority(it) > officePriority(newest[owner[id]]) {
				owner[id] = room
			}
		}
	}
	for i, r := range rooms {
		c := studio.Crew{Room: r.id, Title: title(r), Active: -1}
		switch r.kind {
		case roomLobby:
			c.Names[0], c.Phase = r.name, "reception"
		case roomLounge:
			c.Phase = "rest"
			j := 0
			for _, b := range resting {
				if owner[b.ID] != "" {
					continue
				}
				c.Names[j], c.Keys[j], c.Employees[j] = b.Name, b.ID, b.ID
				j++
				if j == len(c.Keys) {
					break
				}
			}
		default:
			it := newest[r.id]
			seatCrew(&c, it)
			for n, id := range c.Employees {
				if id != "" && owner[id] != r.id {
					c.Names[n], c.Keys[n], c.Employees[n] = "", "", ""
					if c.Active == n {
						c.Active = -1
					}
				}
			}
		}
		crews[i] = c
	}
	// One lead presents at the executive desk. Other decisions keep their door markers and remain in the inbox.
	for i := len(list) - 1; i >= 0; i-- {
		it := list[i]
		if it.Status != protocol.BotItemNeedsYou || it.Studio.Phase != "review" {
			continue
		}
		if n := slices.IndexFunc(crews[:], func(c studio.Crew) bool { return c.Job == it.ID && c.Names[0] != "" }); n >= 0 {
			crews[n].Reporting = true
			break
		}
	}
	return &crews
}

// Accepted teams stay at their desks. Failures remain actionable even when no agent started.
func seatCrew(c *studio.Crew, it protocol.BotItem) {
	m := it.Studio
	if m == nil {
		return
	}
	c.Job = it.ID
	c.Names[0], c.Keys[0] = m.Lead, it.BotID
	c.Employees[0] = it.BotID
	if m.ActiveID != "" && m.ActiveID == it.AgentID {
		c.Active = 0
	}
	for i, h := range m.Hires[:min(3, len(m.Hires))] {
		if h.AgentID == "" {
			continue
		}
		c.Names[i+1], c.Keys[i+1] = h.Role, h.AgentID
		c.Employees[i+1] = it.StudioEmployeeID(i + 1)
		if m.ActiveID == h.AgentID {
			c.Active = i + 1
		}
	}
	switch it.Status {
	case protocol.BotItemClosed:
		c.Phase, c.Active = "idle", -1
		return
	case protocol.BotItemInProgress, protocol.BotItemNeedsYou:
		c.Phase = m.Phase
	}
	if m.Phase == "stopped" {
		c.Phase, c.Active = "stopped", -1
	}
	c.NeedsYou = it.Status == protocol.BotItemNeedsYou || m.Phase == "review" || m.Phase == "stopped"
}

type officeSummary struct {
	running, decisions, blocked, staff int
	cost                               float64
}

func summarizeOffice(items []protocol.BotItem, bots []protocol.Bot, now time.Time) officeSummary {
	var s officeSummary
	list := officeItems(items, "")
	s.staff = len(officeRoster(list, bots))
	for _, it := range list {
		for _, charge := range it.Studio.Charges {
			at := charge.At.In(now.Location())
			if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
				s.cost += charge.USD
			}
		}
	}

	for _, it := range officeQueue(list) {
		switch officePriority(it) {
		case 4:
			s.running++
		case 3:
			s.decisions++
		case 2:
			s.blocked++
		}
	}
	return s
}

func acceptedStages(done []bool) int {
	n := 0
	for i, r := range rooms {
		if r.kind == roomStage && done[i] {
			n++
		}
	}
	return n
}

// Permission and question prompts belong to the active agent. The underlying job remains in progress on the host.
func officeAttention(items []protocol.BotItem, agents []protocol.AgentSnapshot, reason string) []protocol.BotItem {
	waiting := map[string]bool{}
	for _, a := range agents {
		if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
			waiting[a.ID] = true
		}
	}
	if len(waiting) == 0 {
		return items
	}
	out := slices.Clone(items)
	for i, it := range out {
		if it.Studio != nil && it.Status == protocol.BotItemInProgress && waiting[it.Studio.ActiveID] {
			out[i].Status = protocol.BotItemNeedsYou
			if it.WaitReason == "" {
				out[i].WaitReason = reason
			}
		}
	}
	return out
}

type officeFloors struct {
	Products [2]string
	Evening  [2]bool
}

type officeEmployee struct {
	key, name string
	seat      int
	item      protocol.BotItem
}

// Each entry opens its latest live conversation, including people between assignments who no longer have a visible desk.
func officeRoster(items []protocol.BotItem, bots []protocol.Bot) []officeEmployee {
	staff := map[string]officeEmployee{}
	for _, b := range bots {
		staff[b.ID] = officeEmployee{key: b.ID, name: b.Name}
	}
	list := officeItems(items, "")
	// A replaced failure is history. Rank it alongside closed work so the latest assignment wins.
	priority := make(map[string]int, len(list))
	for _, it := range officeQueue(list) {
		priority[it.ID] = officePriority(it)
	}
	for _, it := range list {
		for n := 0; n <= len(it.Studio.Hires); n++ {
			name := it.Studio.Lead
			if n > 0 {
				h := it.Studio.Hires[n-1]
				if h.AgentID == "" {
					continue
				}
				name = h.Role
			}
			key := it.StudioEmployeeID(n)
			if key == "" {
				continue
			}
			if prev := staff[key]; prev.item.Studio != nil && priority[prev.item.ID] >= priority[it.ID] {
				continue
			}
			staff[key] = officeEmployee{key, name, n, it}
		}
	}
	out := make([]officeEmployee, 0, len(staff))
	for _, person := range staff {
		out = append(out, person)
	}
	slices.SortFunc(out, func(a, b officeEmployee) int {
		if a.name == b.name {
			return strings.Compare(a.key, b.key)
		}
		return strings.Compare(a.name, b.name)
	})
	return out
}

func officeAttendance(crews *[12]studio.Crew, off map[string]string) *[12]studio.Crew {
	if len(off) == 0 {
		return crews
	}
	out := *crews
	for i := range out {
		c := &out[i]
		if c.Phase != "idle" || c.Job == "" {
			continue
		}
		for n, id := range c.Employees {
			if off[id] == c.Job {
				c.Names[n], c.Keys[n], c.Employees[n] = "", "", ""
			}
		}
	}
	return &out
}
