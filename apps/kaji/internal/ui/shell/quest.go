package shell

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The field party is a draft. Crossing a gate or choosing a captain never
// runs a session. Only sealing the commission sends a request to this host.
type party struct {
	project, captain, brief, report *core.Signal[string]
	phase, seats, index             *core.Signal[int]
	writing, atlas, night           *core.Signal[bool]
	stars                           *core.Persisted[[]string]
	jump, approach, walk, gate      *core.Signal[int]
	game                            *state.StudioState
}

func newParty(cx *core.Scope) *party {
	str := func() *core.Signal[string] { return core.NewSignal(cx, "") }
	return &party{project: str(), captain: str(), brief: str(), report: str(), phase: core.NewSignal(cx, 0), seats: core.NewSignal(cx, 0), index: core.NewSignal(cx, 0),
		writing: core.NewSignal(cx, false), atlas: core.NewSignal(cx, false), night: core.NewSignal(cx, false),
		stars: core.NewPersisted(cx, "kaji.sky.stars", []string(nil), core.PersistOptions{}), walk: core.NewSignal(cx, 0), gate: core.NewSignal(cx, 0), jump: core.NewSignal(cx, 0), approach: core.NewSignal(cx, 0)}
}

// seatCount is the party's team size: the one picked, else the company's default team size, within the company's specialists per room.
func (p *party) seatCount() int {
	profile := p.game.Profile.Get()
	if n := p.seats.Get(); n > 0 {
		return min(n, profile.Hires)
	}
	return profile.Seats
}

func (p *party) reset() {
	p.project.Set("")
	p.captain.Set("")
	p.brief.Set("")
	p.report.Set("")
	p.phase.Set(0)
	p.writing.Set(false)
	p.index.Set(0)
}
func (j *journey) collect() {
	p := j.party
	room := place(j.here.GetUntracked()).room
	stars := p.stars.GetUntracked()
	if slices.Contains(stars, room) {
		return
	}
	_ = p.stars.Set(append(slices.Clone(stars), room))
}
func (j *journey) contract() (string, state.NavSection) {
	p, cx := j.party, j.cx
	switch p.phase.Get() {
	case 1:
		return locales.SkyPickBase(cx), state.NavProjects
	case 2:
		return locales.SkyPickLead(cx), state.NavBotHub
	case 3:
		return locales.SkyToForge(cx), state.NavWorkspace
	case 4:
		return locales.SkyReport(cx), state.NavFleet
	case 5:
		return locales.SkyReward(cx), state.NavAutomations
	}
	return locales.SkyStart(cx), state.NavHome
}

func (j *journey) selectBase(id string) {
	j.party.project.Set(id)
	j.party.phase.Set(2)
	j.travel(state.NavBotHub)
}
func (j *journey) selectCaptain(id string) {
	j.party.captain.Set(id)
	j.party.phase.Set(3)
	j.travel(state.NavWorkspace)
}
func (j *journey) loadout() (string, string, bool) {
	p, a := j.party, j.app
	base, captain := locales.StudioPractice(j.cx), "Mira · Demo"
	projectID, botID := p.project.Get(), p.captain.Get()
	if projectID != "" {
		base = ""
		for _, pr := range a.Projects.Get() {
			if pr.ID == projectID {
				base = pr.Name
				break
			}
		}
	}
	if botID != "" {
		captain = ""
		for _, b := range a.Bots.Bots.Get() {
			if b.ID == botID && !b.Paused {
				captain = b.Name + " · " + b.Provider
				break
			}
		}
	}
	return base, captain, base != "" && captain != ""
}
func (j *journey) seal() {
	p := j.party
	_, _, valid := j.loadout()
	brief := strings.TrimSpace(p.brief.GetUntracked())
	if !valid || brief == "" || p.game == nil || !p.game.Ready.GetUntracked() || p.game.Busy.GetUntracked() {
		return
	}
	off := false
	starter := protocol.BotCreateRequest{Name: "Mira", Provider: "demo", Purpose: locales.SkyContract(j.cx), PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff}
	order := protocol.StudioOrder{Room: "product", BotID: p.captain.GetUntracked(), ProjectID: p.project.GetUntracked(), Seats: core.Untracked(j.cx, p.seatCount), Brief: brief}
	p.game.Dispatch(order, starter, func(it protocol.BotItem) {
		// Dispatch runs on the host. A late response must not move the player
		// away from a new conversation or replace a second draft.
		if p.project.GetUntracked() != order.ProjectID || p.captain.GetUntracked() != order.BotID || strings.TrimSpace(p.brief.GetUntracked()) != brief {
			return
		}
		p.report.Set(it.ID)
		p.phase.Set(4)
		p.brief.Set("")
		if j.here.GetUntracked() == state.NavWorkspace && p.writing.GetUntracked() && !j.journal.GetUntracked() {
			j.travel(state.NavFleet)
		}
	})
}

// Every district has its own action in the world. The underlying host tools
// remain an explicit secondary destination for editing files and configuration.
func (j *journey) guide(d location) visitor {
	a, cx, p := j.app, j.cx, j.party
	v := visitor{name: d.guide, line: d.prompt(cx)}
	add := func(name string, icon func() *core.SVG, act func()) {
		v.choices = append(v.choices, choice{name, icon, act})
	}
	cycle := func(n int) {
		if n <= 1 {
			return
		}
		add(locales.SkyPrev(cx), lucide.ChevronLeft, func() { p.index.Set((p.index.GetUntracked() + n - 1) % n) })
		add(locales.SkyNext(cx), lucide.ChevronRight, func() { p.index.Set((p.index.GetUntracked() + 1) % n) })
	}
	switch d.nav {
	case state.NavHome:
		v.line = locales.SkyPitch(cx)
		add(locales.SkyPickBase(cx), lucide.Compass, func() { p.phase.Set(1); j.travel(state.NavProjects) })
		add(locales.SkySample(cx), lucide.Sparkles, func() { p.reset(); p.brief.Set(locales.SkyBrief(cx)); p.phase.Set(3); j.travel(state.NavWorkspace) })
		add(locales.SkyReport(cx), lucide.Telescope, func() { j.travel(state.NavFleet) })
	case state.NavProjects:
		projects := a.Projects.Get()
		i := p.index.Get() % (len(projects) + 1)
		name, id, desc := locales.StudioPractice(cx), "", locales.SkyDemo(cx)
		if i > 0 {
			pr := projects[i-1]
			name, id, desc = pr.Name, pr.ID, pr.Path
		}
		v.line = fmt.Sprintf("◆ %02d / %02d    %s\n%s", i+1, len(projects)+1, name, desc)
		add(locales.SkyPickBase(cx), lucide.FolderGit2, func() { j.selectBase(id) })
		cycle(len(projects) + 1)
	case state.NavBotHub:
		bots := slices.DeleteFunc(slices.Clone(a.Bots.SortedBots()), func(b protocol.Bot) bool { return b.Paused })
		i := p.index.Get() % (len(bots) + 1)
		name, id, desc := "Mira · Demo", "", locales.SkyDemo(cx)
		if i > 0 {
			b := bots[i-1]
			info := locales.StudioReal(cx)
			if b.Provider == "demo" {
				info = locales.SkyDemo(cx)
			}
			name, id, desc = b.Name+" · "+b.Provider, b.ID, b.Purpose+"  "+info
		}
		v.line = fmt.Sprintf("◆ %02d / %02d    %s\n%s", i+1, len(bots)+1, name, desc)
		add(locales.SkyPickLead(cx), lucide.Crown, func() { j.selectCaptain(id) })
		cycle(len(bots) + 1)
	case state.NavWorkspace:
		base, captain, valid := j.loadout()
		info := locales.SkyDemo(cx)
		if id := p.captain.Get(); id != "" && !slices.ContainsFunc(a.Bots.Bots.Get(), func(b protocol.Bot) bool { return b.ID == id && b.Provider == "demo" }) {
			info = locales.StudioReal(cx)
			for _, pr := range a.Projects.Get() {
				if pr.ID == p.project.Get() {
					if pr.IsGitRepo {
						info += "  ·  " + locales.StudioTree(cx)
					} else {
						info += "  ·  " + locales.StudioFolder(cx)
					}
				}
			}
		}
		v.line = base + "    ◆    " + captain + "\n" + info
		if valid {
			add(locales.SkyPrepare(cx), lucide.NotebookPen, func() { p.writing.Set(true) })
			add(fmt.Sprintf("%s  × %d", locales.StudioSeats(cx), p.seatCount()), lucide.UsersRound, func() { p.seats.Set(p.seatCount()%p.game.Profile.Get().Hires + 1) })
		}
		add(locales.SkyPickLead(cx), lucide.Crown, func() { j.travel(state.NavBotHub) })
	case state.NavFleet:
		items := p.game.Items()
		if len(items) == 0 {
			v.line = locales.StudioEmpty(cx)
			add(locales.SkyPrepare(cx), lucide.NotebookPen, func() { j.travel(state.NavWorkspace) })
			break
		}
		idx := p.index.Get() % len(items)
		if id := p.report.Get(); id != "" {
			for k, it := range items {
				if it.ID == id {
					idx = k
					break
				}
			}
		}
		it := items[idx]
		desc := it.Summary
		if desc == "" {
			desc = it.WaitReason
		}
		if desc == "" {
			desc = locales.StudioWorking(cx)
		}
		if it.Studio != nil {
			desc = it.Studio.Lead + "   ◆   " + desc
			for _, hire := range it.Studio.Hires {
				if hire.Report != "" {
					desc += "\n\n" + hire.Role + "   ◆   " + hire.Report
				}
			}
			if it.Studio.Phase == "review" && it.Status == protocol.BotItemNeedsYou {
				add(fmt.Sprintf("%s   +%d XP", locales.StudioAccept(cx), 100+25*len(it.Studio.Hires)), lucide.CheckCheck, func() { p.game.Accept(it) })
			}
			if it.Status == protocol.BotItemClosed && it.Studio.Phase == "review" {
				add(locales.SkyReward(cx), lucide.Sparkles, func() { p.night.Set(true); p.phase.Set(5); j.travel(state.NavAutomations) })
			}
		}
		v.line = it.Title + "\n" + desc
		if len(items) > 1 {
			add(locales.SkyNext(cx), lucide.ChevronRight, func() { p.report.Set(items[(idx+1)%len(items)].ID) })
		}
		add(locales.SkyRedo(cx), lucide.Compass, func() { p.reset(); j.travel(state.NavHome) })
	case state.NavAutomations:
		list := a.Schedules.Get()
		if len(list) > 0 {
			sc := list[p.index.Get()%len(list)]
			v.line = sc.Name + "\n" + sc.Cron
			label := locales.SchedulesPause(cx)
			if sc.Paused {
				label = locales.SchedulesResume(cx)
			}
			add(label, lucide.Timer, func() { a.SetSchedulePaused(sc, !sc.Paused) })
			cycle(len(list))
		} else {
			v.line = j.status(d) + "\n" + locales.CampusClock(cx)
		}
		if j.xp() > 0 {
			label := locales.SkyNight(cx)
			if p.night.Get() {
				label = locales.SkyDay(cx)
			}
			add(label, lucide.Sparkles, func() { p.night.Update(func(b bool) bool { return !b }) })
		}
		add(locales.CampusRelay(cx), lucide.Radio, func() { j.travel(state.NavSettings) })
	case state.NavSettings:
		v.line = locales.CampusMessage(cx) + "    ◆    " + a.ActiveHostName() + "\n" + locales.SkyFind(cx)
		add(locales.SettingsTheme(cx), lucide.Palette, a.Shell.CycleTheme)
		add(locales.HostPair(cx), lucide.Radio, func() { a.PairDialogOpen.Set(true) })
		add(locales.SkyRedo(cx), lucide.Compass, func() { p.reset(); j.travel(state.NavHome) })
	}
	return v
}

func (j *journey) scroll(cx *core.Scope) core.Node {
	cx.SetSubtreeAppearance(core.AppearanceDark)
	p := j.party
	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
		motion.Input{TestID: "quest-brief", Value: p.brief.Get, OnChange: p.brief.Set, LabelFunc: func() string { return locales.StudioBrief(cx) }, PlaceholderFunc: func() string { return locales.StudioBrief(cx) }},
		core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				send := badge("quest-seal", lucide.Send, func() string { return locales.SkySign(cx) }, true, j.seal)
				send.Disabled = func() bool {
					_, _, valid := j.loadout()
					return !valid || strings.TrimSpace(p.brief.Get()) == "" || p.game.Busy.Get() || !p.game.Ready.Get()
				}
				return send
			}),
			badge("quest-cancel", lucide.ChevronLeft, func() string { return locales.ShellBack(cx) }, false, func() { p.writing.Set(false) }),
			core.Show{When: p.game.Busy.Get, Then: func(*core.Scope) core.Node {
				return theme.Textf(func() string { return locales.StudioPlanning(cx) }, 14, ui.Medium, mint)
			}},
		}},
	}}
}
