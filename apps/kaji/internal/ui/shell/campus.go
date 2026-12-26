package shell

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/beach"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/city"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	// The Studio's crest follows the host's company type through journey.icon; the gamepad here is the game studio's.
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

type destination uint8

const (
	campusGrounds destination = iota
	coast
	downtown
	streetEntrance
)

type journey struct {
	gear             *equipment
	entry            int
	crossing         city.Crossing
	details, message *core.Signal[bool]
	app              *state.AppState
	cx               *core.Scope
	// The destination is independent of the operational panel. Walking around
	// must never change the user's current checkout or create a workspace.
	here         *core.Signal[state.NavSection]
	speaking     *core.Signal[int]
	journal      *core.Signal[bool]
	explored     *core.Signal[bool]
	outing       *core.Signal[destination]
	startInTools *core.Persisted[bool]
	party        *party
	visited      *core.Persisted[[]string]
	// fromControlRoom marks the return from the control room a narrow window showed in place of the world.
	fromControlRoom bool
	guideWMemo      *core.Memo[core.Points]
	hasGuideMemo    *core.Memo[bool]
	bannerHMemo     *core.Memo[core.Points]
}

func newJourney(cx *core.Scope, app *state.AppState) *journey {
	j := &journey{gear: newEquipment(cx), app: app, cx: cx, here: core.NewSignal(cx, app.ActiveNav.GetUntracked().Canonical()), speaking: core.NewSignal(cx, -1),
		journal: core.NewSignal(cx, false), party: newParty(cx), startInTools: core.NewPersisted(cx, "kaji.campus.startInTools", false, core.PersistOptions{}),
		visited: core.NewPersisted(cx, "kaji.campus.visited", []string(nil), core.PersistOptions{})}
	j.journal.Set(j.startInTools.GetUntracked())
	j.outing = core.NewSignal(cx, campusGrounds)
	j.explored = core.NewSignal(cx, !j.journal.GetUntracked())
	j.details = core.NewSignal(cx, j.journal.GetUntracked())
	j.message = core.NewSignal(cx, false)
	cx.Effect(func() {
		app.ActivePane.Get()
		app.SelectedWorkspaceID.Get()
		j.message.Set(false)
	})
	cx.Effect(func() {
		if app.Shell.FocusComposer.Get() {
			j.message.Set(true)
		}
	})
	if !j.journal.GetUntracked() {
		app.SidebarOpen.Set(false)
		app.ExplorerOpen.Set(false)
		j.here.Set(state.NavHome)
	}
	host := app.ActiveHostID.GetUntracked()
	cx.Effect(func() {
		if id := app.ActiveHostID.Get(); id != host {
			host = id
			j.gear.open.Set(false)
			j.outing.Set(campusGrounds)
			j.party.reset()
			j.party.night.Set(false)
			j.speaking.Set(-1)
		}
	})
	// Explicit navigation via a notification, shortcut or another pane always
	// reaches its target, even when a player previously left the journal closed.
	last := app.ActiveNav.GetUntracked()
	cx.Effect(func() {
		nav := app.ActiveNav.Get()
		if nav == last {
			return
		}
		last = nav
		j.outing.Set(campusGrounds)
		cx.Untrack(func() {
			if app.CompactLayout.Get() {
				// The world stays closed until the window is wide again, and then opens at the desk of the page the user left.
				j.journal.Set(nav != state.NavStudio)
				return
			}
			if j.fromControlRoom {
				j.fromControlRoom = false
				return
			}
			j.speaking.Set(-1)
			j.here.Set(nav.Canonical())
			if nav == state.NavHome && j.entry == studio.LeaveOffice {
				j.setJournal(false)
			} else if nav != state.NavStudio {
				j.entry = 0
				j.setJournal(true)
			}
		})
	})
	cx.Effect(func() {
		if app.Home.FocusDispatch.Get() && app.HomeShown() && !app.CompactLayout.Get() {
			cx.Untrack(func() { j.setJournal(true) })
		}
	})
	j.guideWMemo = core.NewMemo(cx, j.computeGuideWidth)
	j.hasGuideMemo = core.NewMemo(cx, func() bool { return j.guideWMemo.Get() > 0 })
	j.bannerHMemo = core.NewMemo(cx, j.computeBannerHeight)
	return j
}

func (j *journey) setJournal(on bool) {
	j.outing.Set(campusGrounds)
	if !on && !j.app.CompactLayout.GetUntracked() {
		j.details.Set(false)
		j.message.Set(false)
		j.app.SidebarOpen.Set(false)
		j.app.ExplorerOpen.Set(false)
	}
	if !on {
		j.explored.Set(true)
	}
	j.journal.Set(on)
}
func (j *journey) stamp(room string) {
	v := j.visited.GetUntracked()
	if !slices.Contains(v, room) {
		_ = j.visited.Set(append(slices.Clone(v), room))
	}
}
func (j *journey) travel(nav state.NavSection) {
	j.entry = 0
	j.party.atlas.Set(false)
	j.party.index.Set(0)
	j.party.writing.Set(false)
	j.speaking.Set(-1)
	j.here.Set(nav)
	// Pin a review by ID so a host event cannot swap the item being read.
	if nav == state.NavFleet && j.party.game != nil && j.party.report.GetUntracked() == "" {
		if items := j.party.game.Items(); len(items) > 0 {
			j.party.report.Set(items[0].ID)
		}
	}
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
	if nav == state.NavSettings {
		// Entering from the map starts at the relay. A pinned section calls OpenSetting immediately afterwards.
		j.app.Shell.MoreDetailOpen.Set(false)
	}
	j.app.ActiveNav.Set(nav)
	j.here.Set(nav)
	j.setJournal(true)
}

// icon is a district's crest. The Studio shows a gamepad for a game studio and an office building for the host's other company types, matching the sidebar stripe; reading the profile tracks it, so a memo or Dynamic that builds the crest redraws it when the profile loads.
func (j *journey) icon(d location) func() *core.SVG {
	if d.nav == state.NavStudio {
		return studio.KindIcon(j.app.StudioCompany.Profile.Get().Kind)
	}
	return d.icon
}

func (j *journey) visitors() []visitor {
	cx, a := j.cx, j.app
	d := place(j.here.Get())
	cast := []visitor{j.guide(d)}
	guest := func(name, line string, choices ...choice) { cast = append(cast, visitor{name, line, choices}) }
	route := func(nav state.NavSection) choice {
		dest := place(nav)
		return choice{dest.title(cx), j.icon(dest), func() { j.travel(nav) }}
	}
	switch d.nav {
	case state.NavHome:
		guest("Ken", locales.CampusFind(cx), route(state.NavProjects), route(state.NavWorkspace))
		guest("Luna", locales.CampusWatch(cx), route(state.NavFleet), route(state.NavBotHub))
	case state.NavProjects:
		for _, pr := range a.Projects.Get() {
			guest(pr.Name, pr.Path, choice{locales.SkyPickBase(cx), lucide.FolderGit2, func() { j.selectBase(pr.ID) }})
			if len(cast) == 4 {
				break
			}
		}
	case state.NavBotHub:
		for _, bot := range a.Bots.SortedBots() {
			next := !bot.Paused
			label := locales.BotsResume(cx)
			var options []choice
			if next {
				options = append(options, choice{locales.SkyPickLead(cx), lucide.Crown, func() { j.selectCaptain(bot.ID) }})
				label = locales.BotsPause(cx)
			}
			options = append(options, choice{label, lucide.Timer, func() { a.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: bot.ID, Paused: &next}) }})
			guest(bot.Name, bot.Provider+"  ·  "+bot.Model+"\n"+bot.Purpose, options...)
			if len(cast) == 4 {
				break
			}
		}
	case state.NavFleet:
		for _, r := range a.Home.Rows.Get() {
			if r.Sub || r.Offline {
				continue
			}
			guest(r.Workspace.Title, r.Summary(cx), choice{locales.StudioTalk(cx), lucide.MessageCircle, func() { a.Home.OpenRow(r); j.setJournal(true) }})
			if len(cast) == 4 {
				break
			}
		}
	case state.NavWorkspace:
		guest("Aya", locales.CampusFind(cx), route(state.NavProjects))
		guest("Sol", locales.CampusRecruit(cx), route(state.NavBotHub))
		guest("Noa", locales.CampusWatch(cx), route(state.NavFleet))
	case state.NavAutomations:
		guest("Sol", locales.CampusWatch(cx), route(state.NavFleet))
		guest("Noa", locales.CampusMessage(cx), route(state.NavSettings))
	case state.NavSettings:
		label := locales.SkyDeskStart(cx)
		if j.startInTools.Get() {
			label = locales.SkyGameStart(cx)
		}
		guest("Aya", locales.CampusEquip(cx), choice{label, lucide.Compass, func() { _ = j.startInTools.Set(!j.startInTools.GetUntracked()) }})
		guest("Sol", locales.CampusMessage(cx), choice{locales.HostPair(cx), lucide.Radio, func() { a.PairDialogOpen.Set(true) }})
		tools := []choice{{locales.NavUsage(cx), lucide.ChartColumn, func() { a.UsageOpen.Set(true) }}}
		if a.Cloudflare != nil {
			tools = append(tools, choice{"Cloudflare", lucide.Cloud, a.Cloudflare.Show})
		}
		guest("Noa", locales.CampusEnergy(cx), tools...)
	}
	return cast
}

func (j *journey) status(d location) string {
	cx, a := j.cx, j.app
	count := func(label string, n int) string { return fmt.Sprintf("%s  ·  %d", label, n) }
	switch d.nav {
	case state.NavHome, state.NavFleet:
		return count(locales.FleetKpiAttention(cx), a.Home.WaitingCount())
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
		Children: []core.Node{theme.Icon(icon, 16, fg), core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: fg(), FlexShrink: core.Shrink(1)}}}}
}

// Keep the host subscription alive across excursions, but only mount one scene and input loop at a time.
func (j *journey) excursion(cx *core.Scope, normal func(*core.Scope) core.Node) core.Node {
	j.party.game = state.NewStudio(cx, j.app)
	return core.Show{When: func() bool { return j.outing.Get() != campusGrounds }, Else: normal, Then: func(cx *core.Scope) core.Node {
		back := locales.CampusMap
		leave := func() {
			j.party.atlas.Set(true)
			j.outing.Set(campusGrounds)
		}
		if dest := j.outing.GetUntracked(); dest == streetEntrance || dest == downtown {
			link := &city.CampusLink{Connect: studio.ConnectPlaza, Cross: func(c city.Crossing) {
				j.travel(state.NavHome)
				j.entry, j.crossing = studio.EnterStreet, c
				j.outing.Set(campusGrounds)
			}}
			if dest == streetEntrance {
				link.Arrival = &j.crossing
				back, leave = locales.CampusPlaza, func() { link.Cross(city.Crossing{Offset: -.8, Orbit: math.Pi}) }
			}
			return city.View(cx, j.app.ActiveHostID.GetUntracked(), back, leave, link)
		}
		return beach.View(cx, back, leave)
	}}
}

func visitorsEqual(a, b []visitor) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].name != b[i].name || a[i].line != b[i].line || len(a[i].choices) != len(b[i].choices) {
			return false
		}
		for k := range a[i].choices {
			if a[i].choices[k].title != b[i].choices[k].title {
				return false
			}
		}
	}
	return true
}

func (j *journey) world(cx *core.Scope, journal func(*core.Scope) core.Node) core.Node {
	a, p := j.app, j.party
	cast := core.NewMemoFunc(cx, j.visitors, visitorsEqual)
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
			return j.current()
		}
		return place(j.here.Get())
	}
	talk := func(i int) {
		if i == studio.EnterOffice {
			j.travel(state.NavStudio)
			return
		}
		if i == studio.PickStar {
			j.collect()
			return
		}
		if i == studio.ToggleAtlas {
			p.atlas.Update(func(b bool) bool { return !b })
			return
		}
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
			if a.Home.HasWaiting() {
				f.Active = 0
			}
			return f
		}
		f := studio.Floor{Room: room().room, Selected: j.speaking.Get(), Active: -1, Explore: true, Map: p.atlas.Get(), Walk: p.walk.Get(), Gate: p.gate.Get(), Entry: j.entry, Crossing: j.crossing, Jump: p.jump.Get(), Approach: p.approach.Get(), Closeup: j.speaking.Get() >= 0,
			Star: !slices.Contains(p.stars.Get(), room().room), Spirit: len(p.stars.Get()) >= 7, Night: p.night.Get(),
			Menu: j.gear.open.Get() || p.atlas.Get() || j.speaking.Get() >= 0 || a.ImportSessionOpen.Get() || a.Bots.NewBotGroupOpen.Get() || a.Shell.PanePicker.Get() != "" || a.PairDialogOpen.Get() || a.CommandOpen.Get() || a.UsageOpen.Get() || a.NewWorkspaceOpen.Get() || a.Shell.OnboardingOpen.Get() || a.Bots.NewBotOpen.Get() || a.Shell.AddProjectOpen.Get() || a.RemoteDesktop.Open.Get() || a.Cloudflare.Showing()}
		if f.Selected < 0 {
			f.Selected = 0
		}
		for i, n := range cast.Get() {
			f.Names[i] = n.name
		}
		if (room().nav == state.NavFleet || room().nav == state.NavHome) && a.Home.HasWaiting() {
			f.Active = 0
		}
		return f
	})
	// A direct journal launch can show a guide without waiting for a drawable. After the first trip, keep the same live renderer across stations.
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Background: ocean}, Children: []core.Node{
		core.View{StyleFunc: func() core.Style {
			if j.journal.Get() {
				if w := j.guideWidth(); w > 0 {
					return core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), Width: core.Pt(w), Overflow: core.Hidden}
				}
				return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Height: core.Pt(j.bannerHeight() + cx.Env().TitleBar().Top - 4), CornerRadius: 12, Overflow: core.Hidden}
			}
			return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
		}, Children: []core.Node{core.Show{When: j.explored.Get, Then: func(cx *core.Scope) core.Node {
			return studio.Stage(cx, "campus", floor.Get, talk, func(room string) {
				for _, d := range campus {
					if d.room == room {
						j.travel(d.nav)
						return
					}
				}
			}, func(c city.Crossing) {
				j.crossing = c
				j.outing.Set(streetEntrance)
			})
		}, Else: func(cx *core.Scope) core.Node {
			type guideArtKey struct {
				guide        string
				compact      bool
				portraitSize core.Points
			}
			artKey := core.NewMemo(cx, func() guideArtKey {
				d := room()
				if !j.hasGuide() {
					return guideArtKey{guide: d.guide, compact: true, portraitSize: min(108, j.bannerHeight()*.75)}
				}
				return guideArtKey{guide: d.guide}
			})
			return core.View{TestID: "journal-guide-art", Style: core.Style{FlexGrow: 1, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gradients: []core.Gradient{core.LinearGradient(176, core.RGB(0x24527b), core.RGB(0x297783), ocean)}}, Children: []core.Node{
				motion.Sky(amber),
				core.Dynamic(func(cx *core.Scope) core.Node {
					k := artKey.Get()
					if k.compact {
						return motion.Portrait(k.guide, k.portraitSize)
					}
					return core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), Overflow: core.Hidden}, Children: []core.Node{
						motion.Backdrop("guide-"+k.guide, core.RGBA(0x101931, .42), core.Transparent, core.Transparent, core.RGBA(0x101931, .25), ocean),
					}}
				}),
			}}
		}}}},
		core.Show{When: j.journal.Get, Then: journal, Else: func(cx *core.Scope) core.Node {
			return j.hud(cx, room, cast.Get, talk)
		}},
	}}
}
