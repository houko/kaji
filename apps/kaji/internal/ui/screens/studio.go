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
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

type studioRoom struct {
	id, name     string
	title, pitch func(*core.Scope) string
	icon         func() *core.SVG
}

var rooms = []studioRoom{
	{"product", "Mira", locales.StudioProduct, locales.StudioPitch, lucide.NotebookPen},
	{"engineering", "Ken", locales.StudioEngineering, locales.StudioBuild, lucide.Hammer},
	{"launch", "Luna", locales.StudioLaunch, locales.StudioShip, lucide.Rocket},
}

func StudioScreen(cx *core.Scope, app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.ActiveHostID.Get()
		return studioGame(cx, app)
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

func studioGame(cx *core.Scope, app *state.AppState) core.Node {
	game := state.NewStudio(cx, app)
	colors := ui.ColorsOf(cx)
	room := core.NewSignal(cx, 0)
	selected := core.NewSignal(cx, 0)
	lead := core.NewSignal(cx, "demo")
	project := core.NewSignal(cx, "")
	brief := core.NewSignal(cx, "")
	seats := core.NewSignal(cx, 2)
	milestone := core.NewSignal(cx, "")
	baseID := core.NewSignal(cx, "")

	currentRoom := func() studioRoom { return rooms[room.Get()] }
	find := func(id string) protocol.BotItem {
		for _, it := range game.Items() {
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
		for _, it := range game.Items() {
			if it.WorkspaceID == workspace && (roomID == "" || it.Studio.Room == roomID) && (last.ID == "" || it.CreatedAt.After(last.CreatedAt)) {
				last = it
			}
		}
		return last
	}
	chooseRoom := func(i int) {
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
	first := true
	cx.Effect(func() {
		if game.Ready.Get() && first {
			first = false
			cx.Untrack(func() {
				if items := game.Items(); len(items) > 0 {
					show(items[0])
				}
			})
		}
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
		for _, it := range game.Items() {
			if it.Status == protocol.BotItemClosed && it.Studio.Phase == "review" {
				total += 100 + 25*len(it.Studio.Hires)
			}
		}
		return total
	}
	progress := func() [3]bool {
		var accepted [3]bool
		ws := find(baseID.Get()).WorkspaceID
		for _, it := range game.Items() {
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
	floor := func() studio.Floor {
		f := studio.Floor{Room: currentRoom().id, Selected: selected.Get(), Active: -1, Accepted: progress()}
		f.Names[0] = candidate().Name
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
		order := protocol.StudioOrder{Room: currentRoom().id, ProjectID: project.Get(), BotID: b.ID, Seats: seats.Get(), Brief: brief.Get(), ContinueFrom: baseID.Get()}
		game.Dispatch(order, starter, func(it protocol.BotItem) {
			if brief.Get() == order.Brief {
				brief.Set("")
			}
			show(it)
		})
	}
	var tabs []core.Node
	for i, r := range rooms {
		tabs = append(tabs, motion.Button{TestID: "studio-room-" + r.id, Selected: func() bool { return room.Get() == i }, LabelFunc: func() string { return r.title(cx) },
			OnPress: func(core.PressEvent) { chooseRoom(i) }, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 4), Gap: 5, CornerRadius: 7},
			StyleFunc: func() core.Style {
				if room.Get() == i {
					return core.Style{Background: ui.Alpha(colors.Accent(), 0.13)}
				}
				return core.Style{}
			},
			Children: []core.Node{ui.Icon(r.icon, 14, colors.Accent), ui.Textf(func() string {
				if progress()[i] {
					return "✓ " + r.title(cx)
				}
				return r.title(cx)
			}, 12, ui.Medium, colors.Text)}})
	}
	row := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}
	small := func(id string, icon func() *core.SVG, title func() string, press func()) core.Node {
		return ui.Button{TestID: id, Icon: icon, TextFunc: title, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: press}
	}
	picker := func(id string, icon func() *core.SVG, label func() string, items []core.Node) core.Node {
		open := core.NewSignal(cx, false)
		return ui.Menu{TestID: id, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, LabelFunc: label,
			Trigger: ui.Button{Icon: icon, TextFunc: label, Variant: ui.ButtonOutline, Size: ui.SizeSmall}, Children: items}
	}
	newLead := func(id string) { lead.Set(id); selected.Set(0); milestone.Set("") }
	botPicker := picker("studio-lead", lucide.UsersRound, func() string { return candidate().Name + " · " + candidate().Provider }, []core.Node{
		ui.MenuItem{TestID: "studio-demo", Icon: lucide.Gamepad2, TextFunc: func() string { return currentRoom().name + " · " + locales.StudioDemo(cx) }, OnSelect: func() { newLead("demo") }},
		ui.MenuItem{TestID: "studio-new-lead", Icon: lucide.Plus, TextFunc: func() string { return locales.StudioHire(cx) + " · " + app.Home.Config.Get().Provider }, OnSelect: func() { newLead("new") }},
		core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
			return ui.MenuItem{TestID: "studio-bot-" + b().ID, Icon: lucide.Bot, TextFunc: func() string { return b().Name + " · " + b().Provider }, Disabled: func() bool { return b().Paused }, OnSelect: func() { newLead(b().ID) }}
		}),
	})
	fresh := func(id string) { project.Set(id); baseID.Set(""); milestone.Set(""); selected.Set(0) }
	projectPicker := picker("studio-project", lucide.FolderOpen, projectName, []core.Node{
		ui.MenuItem{TestID: "studio-practice", TextFunc: func() string { return locales.StudioPractice(cx) }, OnSelect: func() { fresh("") }},
		core.Each(app.Projects.Get, func(p protocol.Project) string { return p.ID }, func(cx *core.Scope, p func() protocol.Project, _ func() int) core.Node {
			return ui.MenuItem{TestID: "studio-project-" + p().ID, TextFunc: func() string { return p().Name + " · " + p().Path }, OnSelect: func() { fresh(p().ID) }}
		}),
	})
	history := core.View{TestID: "studio-history", Style: core.Style{Gap: 8}, Children: []core.Node{
		ui.Textf(func() string { return locales.StudioHistory(cx) }, 15, ui.Medium, colors.Text),
		core.Show{When: func() bool { return len(game.Items()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return ui.Textf(func() string { return locales.StudioEmpty(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Each(game.Items, func(it protocol.BotItem) string { return it.ID }, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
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
			actions = append(actions, ui.Button{TestID: "studio-accept", Icon: lucide.CheckCheck, Size: ui.SizeSmall, TextFunc: func() string { return fmt.Sprintf("%s  +%d XP", locales.StudioAccept(cx), 100+len(m.Hires)*25) }, OnPress: func() { game.Accept(it) }})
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
		limits = append(limits, ui.MenuItem{TestID: fmt.Sprintf("studio-limit-%d", n), Text: fmt.Sprint(n), OnSelect: func() { seats.Set(n) }})
	}
	controls := core.View{Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: 4}, Children: tabs},
		core.View{Style: core.Style{CornerRadius: 12, Overflow: core.Hidden}, Children: []core.Node{studio.View(cx, floor, selected.Set, func() { chooseRoom((room.Get() + 1) % len(rooms)) })}},
		ui.Textf(func() string { return locales.StudioHint(cx) }, 12, ui.Regular, colors.Muted),
		core.Show{When: func() bool { return progress() == [3]bool{true, true, true} }, Then: func(cx *core.Scope) core.Node {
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
			ui.Button{TestID: "studio-assign", Icon: lucide.Send, Busy: game.Busy.Get, TextFunc: func() string { return locales.StudioAssign(cx) }, OnPress: dispatch,
				Disabled: func() bool {
					return !game.Ready.Get() || candidate().Paused || strings.TrimSpace(brief.Get()) == "" || find(baseID.Get()).Status == protocol.BotItemInProgress
				}},
			small("studio-reset", lucide.Plus, func() string { return locales.StudioNew(cx) }, func() { fresh(project.Get()) }),
		}},
	}}
	return core.View{TestID: "studio-surface", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
		screenHeader(cx, app, lucide.Gamepad2, func() string { return locales.NavStudio(cx) }, core.View{Style: row, Children: []core.Node{
			ui.Icon(lucide.Crown, 16, colors.Accent),
			ui.Textf(func() string { return fmt.Sprintf("Lv.%d  ·  %d XP", 1+xp()/300, xp()) }, 13, ui.Medium, colors.Text),
			motion.IconButton{TestID: "studio-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: game.Refresh},
		}}),
		core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(16)}, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(1140), Gap: 20}, StyleFunc: func() core.Style {
					if cx.Env().Window().Width >= 1100 {
						return core.Style{Direction: core.Row}
					}
					return core.Style{}
				},
					Children: []core.Node{core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{controls}},
						core.View{StyleFunc: func() core.Style {
							if cx.Env().Window().Width >= 1100 {
								return core.Style{Width: core.Pt(242)}
							}
							return core.Style{}
						}, Children: []core.Node{history}},
					}},
			}},
		}},
	}}
}
