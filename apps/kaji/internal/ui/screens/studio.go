package screens

import (
	"fmt"
	"slices"
	"strings"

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
	colors := ui.ColorsOf(cx)
	room := core.NewSignal(cx, 0)
	menu := core.NewSignal(cx, false)
	selected := core.NewSignal(cx, 0)
	lead := core.NewSignal(cx, "demo")
	project := core.NewSignal(cx, "")
	brief := core.NewSignal(cx, "")
	seats := core.NewSignal(cx, 2)
	milestone := core.NewSignal(cx, "")
	baseID := core.NewSignal(cx, "")

	currentRoom := func() studioRoom { return rooms[room.Get()] }
	items := func() []protocol.BotItem { return withStudioFixture(game.Items()) }
	find := func(id string) protocol.BotItem {
		for _, it := range items() {
			if it.ID == id {
				return it
			}
		}
		return protocol.BotItem{}
	}
	current := func() protocol.BotItem { return find(milestone.Get()) }
	// Looking at a room must not rewind the handoff to the next team.
	latest := func(workspace, roomID string) protocol.BotItem {
		var last protocol.BotItem
		for _, it := range items() {
			if it.WorkspaceID == workspace && (roomID == "" || it.Studio.Room == roomID) && (last.ID == "" || it.CreatedAt.After(last.CreatedAt)) {
				last = it
			}
		}
		return last
	}
	choseRoom := false
	chooseRoom := func(i int) {
		choseRoom = true
		selected.Set(0)
		if room.Get() == i {
			return
		}
		room.Set(i)
		base := find(baseID.Get())
		last := latest(base.WorkspaceID, rooms[i].id)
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
		baseID.Set(latest(item.WorkspaceID, "").ID)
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
			if (!menu.Get() || restore) && brief.Get() == "" && !game.Busy.Get() {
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
	busy := func(id string) bool {
		return slices.ContainsFunc(items(), func(it protocol.BotItem) bool { return it.BotID == id && it.Status == protocol.BotItemInProgress })
	}
	// Staff on a break: hired bots without an assignment in progress.
	resting := func() []protocol.Bot {
		var idle []protocol.Bot
		for _, b := range withStudioFixtureBots(app.Bots.SortedBots()) {
			if !busy(b.ID) {
				idle = append(idle, b)
			}
		}
		return idle
	}
	// Every office room's crew is rebuilt only when the items, the staff, the project or the language change, never per frame.
	crews := crewMemo(cx, items, resting, project.Get, func(r studioRoom) string { return r.title(cx) })
	crewOf := func(i int) studio.Crew { return crews.Get()[i] }
	floor := func() studio.Floor {
		f := studio.Floor{Room: currentRoom().id, Selected: selected.Get(), Active: -1, Menu: menu.Get(), Closeup: menu.Get(), Office: true, Crews: crews.Get()}
		f.Names[0] = candidate().Name
		if currentRoom().kind == roomLounge {
			for i, b := range resting()[:min(len(f.Names), len(resting()))] {
				f.Names[i] = b.Name
			}
			return f
		}
		it := current()
		if m := it.Studio; m != nil {
			f.Names[0] = m.Lead
			if m.ActiveID == it.AgentID {
				f.Active = 0
			}
			for i, h := range m.Hires[:min(3, len(m.Hires))] {
				if h.AgentID != "" {
					f.Names[i+1] = h.Role
					if m.ActiveID == h.AgentID {
						f.Active = i + 1
					}
				}
			}
		}
		return f
	}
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
		if b.Paused || strings.TrimSpace(brief.Get()) == "" {
			return
		}
		off := false
		starter := protocol.BotCreateRequest{Name: b.Name, Purpose: currentRoom().title(cx), Provider: b.Provider, Model: b.Model, PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff}
		order := protocol.StudioOrder{Room: currentRoom().id, ProjectID: project.Get(), BotID: b.ID, Seats: seats.Get(), Brief: brief.Get(), ContinueFrom: latest(find(baseID.Get()).WorkspaceID, "").ID}
		game.Dispatch(order, starter, func(it protocol.BotItem) {
			if brief.Get() == order.Brief {
				brief.Set("")
			}
			show(it)
		})
	}
	white := func() core.Color { return core.RGB(0xfff9ee) }
	gold := func() core.Color { return core.RGB(0xffdc89) }
	midnight := func() core.Color { return core.RGB(0x152742) }
	glass := core.RGBA(0x10223f, .86)
	var tabs []core.Node
	// Rooms wrap into rows: six per row on the desktop and three on a phone.
	basis := core.Pct(15)
	if terminal {
		basis = core.Pct(30)
	}
	for i, r := range rooms {
		tabs = append(tabs, motion.Button{TestID: "studio-room-" + r.id, Selected: func() bool { return room.Get() == i }, LabelFunc: func() string { return r.title(cx) },
			OnPress: func(core.PressEvent) { chooseRoom(i); menu.Set(false) }, Style: core.Style{FlexGrow: 1, FlexBasis: basis, MinWidth: core.Pt(0), Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 4), Gap: 5, CornerRadius: 22},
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
	fresh := func(id string) { choseRoom = true; project.Set(id); baseID.Set(""); milestone.Set(""); selected.Set(0) }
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
		core.Each(items, func(it protocol.BotItem) string { return it.ID }, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
			return motion.Button{TestID: "studio-item-" + item().ID, OnPress: func(core.PressEvent) { show(item()) }, LabelFunc: func() string { return item().Title },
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
		for i, name := range floor().Names {
			if name == "" {
				continue
			}
			team = append(team, small(fmt.Sprintf("studio-npc-%d", i), lucide.Bot, func() string { return name }, func() { selected.Set(i) }))
		}
		actions = append(actions, small("studio-talk", lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() {
			if !app.OpenAgent(agentID) {
				app.OpenWorkspacePane(it.WorkspaceID, state.PaneChat)
				app.SelectAgent(agentID)
			}
		}), small("studio-diff", lucide.GitBranch, func() string { return locales.PaneDiff(cx) }, func() { app.OpenWorkspacePane(it.WorkspaceID, state.PaneDiff) }))
		if m.ActiveID != "" {
			actions = append(actions, small("studio-stop", lucide.Square, func() string { return locales.StudioStop(cx) }, func() { app.Bots.StopAgent(m.ActiveID) }))
		}
		if m.Phase == "review" && it.Status == protocol.BotItemNeedsYou {
			actions = append(actions, motion.Action{TestID: "studio-accept", Icon: lucide.CheckCheck, Size: ui.SizeSmall, TextFunc: func() string { return fmt.Sprintf("%s  +%d XP", locales.StudioAccept(cx), 100+len(m.Hires)*25) }, OnPress: func() { game.Accept(it) }})
		}
		return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
			core.View{Style: row, Children: team},
			ui.Textf(func() string { return actor + " · " + studioPhase(cx, it) }, 14, ui.Medium, colors.Accent),
			core.Text{Content: nonEmptyStr(it.WaitReason, nonEmptyStr(report, it.Title)), MaxLines: 6, Style: core.Style{FontSize: 13}, StyleFunc: ui.Colored(colors.Text)},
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
		core.Show{When: func() bool { return len(app.Bots.SortedBots()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return ui.Textf(func() string { return locales.StudioNoStaff(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
			return core.View{Style: row, Children: []core.Node{
				ui.Icon(lucide.Bot, 15, colors.Accent),
				core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{ui.Textf(func() string {
					status := locales.StudioResting(cx)
					if busy(b().ID) {
						status = locales.StudioBusy(cx)
					}
					return b().Name + " · " + status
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
		motion.Input{TestID: "studio-brief", Value: brief.Get, OnChange: brief.Set, LabelFunc: func() string { return locales.StudioBrief(cx) }, PlaceholderFunc: func() string { return locales.StudioBrief(cx) }},
		core.View{Style: row, Children: []core.Node{
			motion.Action{TestID: "studio-assign", Icon: lucide.Send, Busy: game.Busy.Get, TextFunc: func() string { return locales.StudioAssign(cx) }, OnPress: dispatch,
				Disabled: func() bool {
					return !game.Ready.Get() || candidate().Paused || strings.TrimSpace(brief.Get()) == "" || find(baseID.Get()).Status == protocol.BotItemInProgress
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
					var last protocol.BotItem
					for _, it := range items() {
						if it.Studio != nil && it.Studio.Room == r.id && (last.ID == "" || it.CreatedAt.After(last.CreatedAt)) {
							last = it
						}
					}
					if last.ID == "" {
						return locales.StudioNoWork(cx)
					}
					return last.Title + " · " + studioPhase(cx, last)
				}, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Muted)},
			}},
			small("studio-go-"+r.id, lucide.ArrowRight, func() string { return locales.StudioGo(cx) }, func() { chooseRoom(i) }),
		}})
	}
	lobby := core.View{TestID: "studio-lobby", Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: append([]core.Node{
		ui.Textf(func() string { return currentRoom().pitch(cx) }, 14, ui.Regular, colors.Text),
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
	open := func(i int) { selected.Set(i); menu.Set(true) }
	// The first edge below the two rows of room tabs.
	below := func() core.Points { return max(15, cx.Env().TitleBar().Top+4) + 86 }
	panel := core.Show{When: menu.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "studio-dialog", StyleFunc: func() core.Style { return core.Style{Top: core.Pt(below())} }, Style: core.Style{Position: core.Absolute, Right: core.Pt(20), Bottom: core.Pt(25), Width: core.Pct(54), MaxWidth: core.Pt(435), Padding: core.All(19), CornerRadius: 21, Gap: 12, Overflow: core.Hidden, Background: core.RGBA(0x101e35, .92), Borders: core.Edges{Top: 2}, BorderColors: core.EdgeColors{Top: gold()}}, Children: []core.Node{
			core.View{Style: row, Children: []core.Node{
				ui.Icon(lucide.Sparkles, 18, gold),
				ui.Textf(func() string { return currentRoom().title(cx) }, 17, ui.Semibold, gold),
				core.View{Style: core.Style{FlexGrow: 1}},
				motion.IconButton{TestID: "studio-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: game.Refresh},
				motion.IconButton{TestID: "studio-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() { menu.Set(false) }},
			}},
			core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{core.View{Style: core.Style{Gap: 20}, Children: []core.Node{controls, history}}}},
		}}
	}}
	hud := core.Show{When: func() bool { return !menu.Get() }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Position: core.Absolute, Bottom: core.Pt(20), Left: core.Pt(16), Right: core.Pt(16), AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
			motion.Button{TestID: "studio-interact", LabelFunc: func() string { return locales.StudioTalk(cx) }, OnPress: func(core.PressEvent) { open(0) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(13, 24), Background: gold(), CornerRadius: 28}, Children: []core.Node{
				ui.Icon(lucide.MessageCircle, 18, midnight),
				ui.Textf(func() string {
					line := locales.StudioTalk(cx)
					if it := current(); it.Studio != nil {
						line = studioPhase(cx, it)
					}
					return candidate().Name + "   ·   " + line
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
			core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(12), Right: core.Pt(12), AlignItems: core.AlignCenter}, StyleFunc: func() core.Style {
				return core.Style{Top: core.Pt(max(15, cx.Env().TitleBar().Top+4))}
			}, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(780), Direction: core.Row, Wrap: core.Wrap, Padding: core.All(5), Gap: 3, Background: glass, CornerRadius: 22}, Children: tabs},
			}},
			core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, Style: core.Style{Position: core.Absolute, Left: core.Pt(16), Gap: 6, Background: glass, CornerRadius: 17, Padding: core.Symmetric(10, 16)}, StyleFunc: func() core.Style {
				if cx.Env().Window().Width < 970 {
					return core.Style{Top: core.Pt(below())}
				}
				return core.Style{Top: core.Pt(max(15, cx.Env().TitleBar().Top+4))}
			}, Children: []core.Node{
				core.View{Style: row, Children: []core.Node{ui.Icon(lucide.Crown, 18, gold), ui.Textf(func() string { return fmt.Sprintf("CEO   Lv.%d   ·   %d XP", 1+xp()/300, xp()) }, 13, ui.Medium, white)}},
				core.View{Style: core.Style{Height: core.Pt(4), Background: core.RGBA(0xffffff, .26), CornerRadius: 2}, Children: []core.Node{core.View{StyleFunc: func() core.Style {
					return core.Style{Width: core.Pct(float32(xp()%300) / 3), Height: core.Pt(4), Background: gold(), CornerRadius: 2}
				}}}},
			}},
			hud, panel,
		}},
	}}
}

// crewMemo keeps the office crews of every room. Crews compare by value, so an item update that changes nobody's seat or status leaves the floor untouched.
func crewMemo(cx *core.Scope, items func() []protocol.BotItem, resting func() []protocol.Bot, project func() string, title func(studioRoom) string) *core.Memo[*[12]studio.Crew] {
	return core.NewMemoFunc(cx, func() *[12]studio.Crew { return studioCrews(items(), resting(), project(), title) }, func(a, b *[12]studio.Crew) bool { return *a == *b })
}

// studioCrews seats every office room in rooms[] order. Rooms that take assignments show the newest assignment of the selected project, or of every workspace when none is selected; the lounge shows up to four resting bots and reception always has its receptionist.
func studioCrews(items []protocol.BotItem, resting []protocol.Bot, project string, title func(studioRoom) string) *[12]studio.Crew {
	var crews [12]studio.Crew
	newest := map[string]protocol.BotItem{}
	for _, it := range items {
		if it.Studio == nil || project != "" && it.Studio.ProjectID != project {
			continue
		}
		if last, ok := newest[it.Studio.Room]; !ok || it.CreatedAt.After(last.CreatedAt) {
			newest[it.Studio.Room] = it
		}
	}
	for i, r := range rooms {
		c := studio.Crew{Room: r.id, Title: title(r), Active: -1}
		switch r.kind {
		case roomLobby:
			c.Names[0], c.Phase = r.name, "reception"
		case roomLounge:
			c.Phase = "rest"
			for j, b := range resting[:min(len(c.Names), len(resting))] {
				c.Names[j], c.Keys[j] = b.Name, b.ID
			}
		default:
			seatCrew(&c, newest[r.id])
		}
		crews[i] = c
	}
	return &crews
}

// seatCrew fills a department from its newest assignment. A closed or stopped assignment, or none, leaves the room empty; one that is waiting or planned seats the team idle.
func seatCrew(c *studio.Crew, it protocol.BotItem) {
	m := it.Studio
	if m == nil || it.Status == protocol.BotItemClosed || m.Phase == "stopped" {
		return
	}
	c.Names[0], c.Keys[0] = m.Lead, it.BotID
	if m.ActiveID != "" && m.ActiveID == it.AgentID {
		c.Active = 0
	}
	for i, h := range m.Hires[:min(3, len(m.Hires))] {
		if h.AgentID == "" {
			continue
		}
		c.Names[i+1], c.Keys[i+1] = h.Role, h.AgentID
		if m.ActiveID == h.AgentID {
			c.Active = i + 1
		}
	}
	switch it.Status {
	case protocol.BotItemInProgress, protocol.BotItemNeedsYou:
		c.Phase = m.Phase
	}
	c.NeedsYou = it.Status == protocol.BotItemNeedsYou || m.Phase == "review"
}
