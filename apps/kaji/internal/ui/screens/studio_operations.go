package screens

import (
	"context"
	"fmt"
	"maps"
	"strconv"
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

func agendaLabel(cx *core.Scope, kind string) string {
	switch kind {
	case "conflict":
		return locales.StudioDeskConflict(cx)
	case "blocked":
		return locales.StudioDeskBlocked(cx)
	case "budget":
		return locales.StudioDeskBudget(cx)
	case "working":
		return locales.StudioDeskWorking(cx)
	case "proposal":
		return locales.StudioDeskProposal(cx)
	case "decision":
		return locales.StudioDeskDecision(cx)
	case "feedback":
		return locales.StudioFeedback(cx)
	case "staffing":
		return locales.StudioDeskStaffing(cx)
	case "action":
		return locales.StudioDeskAction(cx)
	case "accepted", "release":
		return locales.StudioDeskLibrary(cx)
	default:
		return locales.StudioDeskQueued(cx)
	}
}

// operationsRooms are the departments with a budget of their own.
var operationsRooms = []string{"product", "design", "engineering", "launch", "ops", "support", "data", "marketing", "meeting", "security"}

// operationsDesk is what the company's operations read and change, for the office's panel and the phone's page.
type operationsDesk struct {
	lifetime context.Context
	// tab is the open one of standup, inbox, library and limits, -1 for none.
	tab, dept      *core.Signal[int]
	busy           *core.Signal[bool]
	query, notice  *core.Signal[string]
	monthly, turns *core.Signal[string]
	budgets        map[string]*core.Signal[string]
	op             protocol.StudioOperations
	todos, issues  []protocol.StudioFinding
	scanned        string
	refresh, save  func()
	scan           func(forge bool)
	apply          func(v protocol.StudioLimits, message string)
}

func newOperationsDesk(cx *core.Scope, game *state.StudioState, selected func() protocol.Project) *operationsDesk {
	lifetime := cx.Context()
	tab := core.NewSignal(cx, -1)
	busy := core.NewSignal(cx, false)
	query := core.NewSignal(cx, "")
	notice := core.NewSignal(cx, "")
	dept := core.NewSignal(cx, 0)
	monthly := core.NewSignal(cx, "")
	turns := core.NewSignal(cx, "")
	budgets := map[string]*core.Signal[string]{}
	for _, r := range operationsRooms {
		budgets[r] = core.NewSignal(cx, "")
	}
	d := &operationsDesk{lifetime: lifetime, tab: tab, dept: dept, busy: busy, query: query, notice: notice, monthly: monthly, turns: turns, budgets: budgets}
	scan := func(forge bool) {
		p := selected()
		if p.ID == "" || p.Path == "" {
			return
		}
		busy.Set(true)
		game.ProjectFindings(p, forge, func(rows []protocol.StudioFinding, ok bool) {
			if lifetime.Err() != nil {
				return
			}
			busy.Set(false)
			if d.scanned != p.ID {
				d.todos = nil
				d.issues = nil
				d.scanned = p.ID
			}
			if forge {
				d.issues = rows
			} else {
				d.todos = rows
			}
			if ok && len(rows) == 0 {
				notice.Set(locales.StudioDeskNoMatches(cx))
			}
		})
	}
	amount := func(n float64) string {
		if n == 0 {
			return ""
		}
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	refresh := func() {
		busy.Set(true)
		game.ReadOperations(func(data protocol.StudioOperations, ok bool) {
			if lifetime.Err() != nil {
				return
			}
			busy.Set(false)
			if !ok {
				return
			}
			notice.Set("")
			d.op = data
			monthly.Set(amount(d.op.Limits.MonthlyUSD))
			turns.Set(amount(float64(d.op.Limits.DailyTurns)))
			for room, field := range budgets {
				field.Set(amount(d.op.Limits.Departments[room]))
			}
			if tab.GetUntracked() < 0 {
				tab.Set(0)
			}
		})
	}
	parse := func(s string) (float64, bool) {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, true
		}
		n, err := strconv.ParseFloat(s, 64)
		return n, err == nil && protocol.ValidStudioBudget(n)
	}
	apply := func(v protocol.StudioLimits, message string) {
		busy.Set(true)
		notice.Set("")
		game.SaveStudioLimits(v, func(limits protocol.StudioLimits, ok bool) {
			if lifetime.Err() != nil {
				return
			}
			busy.Set(false)
			if ok {
				d.op.Limits = limits
				notice.Set(message)
			}
		})
	}
	save := func() {
		v := d.op.Limits
		v.Departments = maps.Clone(v.Departments)
		if v.Departments == nil {
			v.Departments = map[string]float64{}
		}
		invalid := func() { notice.Set(locales.StudioInvalidLimits(cx)) }
		var ok bool
		if v.MonthlyUSD, ok = parse(monthly.GetUntracked()); !ok {
			invalid()
			return
		}
		v.DailyTurns = 0
		if raw := strings.TrimSpace(turns.GetUntracked()); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 || n > 1000000 {
				invalid()
				return
			}
			v.DailyTurns = n
		}
		for room, field := range budgets {
			n, ok := parse(field.GetUntracked())
			if !ok {
				invalid()
				return
			}
			if n > 0 {
				v.Departments[room] = n
			} else {
				delete(v.Departments, room)
			}
		}
		apply(v, locales.StudioDeskLimitsSaved(cx))
	}
	d.scan, d.refresh, d.apply, d.save = scan, refresh, apply, save
	return d
}

// entries are the findings of a tab, with what the project's scan found while it is the inbox's project.
func (d *operationsDesk) entries(tab int, selected func() protocol.Project) []protocol.StudioFinding {
	switch tab {
	case 1:
		if p := selected(); p.ID != "" && p.ID == d.scanned {
			return append(append(append([]protocol.StudioFinding{}, d.op.Attention...), d.issues...), d.todos...)
		}
		return d.op.Attention
	case 2:
		return d.op.Knowledge
	}
	return d.op.Minutes
}

// pack exports a release's sources on the host and says where they went.
func (d *operationsDesk) pack(game *state.StudioState, it protocol.BotItem) {
	d.busy.Set(true)
	d.notice.Set("")
	game.Package(it, func(pkg protocol.StudioPackage, ok bool) {
		if d.lifetime.Err() != nil {
			return
		}
		d.busy.Set(false)
		if ok {
			d.notice.Set(fmt.Sprintf("%s · %d B", pkg.Path, pkg.Bytes))
		}
	})
}

func companyOperations(cx *core.Scope, game *state.StudioState, roomName func(string, int) string, find func(string) protocol.BotItem, show func(protocol.BotItem), selected func() protocol.Project, saveDraft func(protocol.StudioFinding) bool) core.Node {
	colors := ui.ColorsOf(cx)
	d := newOperationsDesk(cx, game, selected)
	tab, dept, busy, query, notice, monthly, turns, budgets, rooms := d.tab, d.dept, d.busy, d.query, d.notice, d.monthly, d.turns, d.budgets, operationsRooms
	scan, refresh, apply, save := d.scan, d.refresh, d.apply, d.save
	row := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}, Children: children}
	}
	button := func(id, title string, press func()) motion.Action {
		return motion.Action{TestID: "studio-ops-" + id, Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return title }, OnPress: press}
	}
	text := func(v string) core.Node { return theme.Textf(func() string { return v }, 13, ui.Regular, colors.Muted) }
	return core.Dynamic(func(cx *core.Scope) core.Node {
		current := tab.Get()
		loading := busy.Get()
		header := button("open", locales.StudioDeskOperations(cx), func() {
			if current < 0 {
				refresh()
			} else {
				tab.Set(-1)
				notice.Set("")
			}
		})
		header.Icon = lucide.NotebookPen
		header.Busy = busy.Get
		if current < 0 || loading {
			return header
		}
		op := &d.op
		total := op.Ledger.Total
		box := core.View{TestID: "studio-ops-panel", Style: core.Style{CornerRadius: 8, Gap: 8, Padding: core.All(10)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
			row(header, button("refresh", locales.UsageRefresh(cx), refresh)),
			text(fmt.Sprintf("%s   $%.4f  ·  %s %d  ·  %s %d", op.Ledger.Month, total.USD, locales.StudioDeskLedgerToday(cx), op.Ledger.Days[op.Today], locales.StudioDeskUnpriced(cx), total.Unpriced)),
		}}
		if op.Practice {
			title, label := locales.StudioDeskDailyPractice(cx, fmt.Sprintf("%02d:00", op.Profile.PracticeHour)), locales.SchedulesPause(cx)
			if op.Limits.PracticePaused {
				title, label = locales.StudioDeskPracticePaused(cx), locales.SchedulesResume(cx)
			}
			box.Children = append(box.Children, row(text(title), button("practice", label, func() {
				v := op.Limits
				v.PracticePaused = !v.PracticePaused
				apply(v, "")
			})))
		}
		var tabs []core.Node
		for i, label := range []string{locales.StudioDeskStandup(cx), locales.StudioDeskInbox(cx) + fmt.Sprintf(" (%d)", len(op.Attention)), locales.StudioDeskLibrary(cx), locales.StudioDeskCeilings(cx)} {
			b := button(strconv.Itoa(i), label, func() {
				notice.Set("")
				tab.Set(i)
				if i == 1 {
					scan(false)
				}
			})
			if current == i {
				b.Variant = ui.ButtonPrimary
			}
			tabs = append(tabs, b)
		}
		box.Children = append(box.Children, row(tabs...), core.Show{When: func() bool { return notice.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "studio-ops-notice", Children: []core.Node{theme.Textf(notice.Get, 13, ui.Medium, colors.Muted)}}
		}})
		if current == 3 {
			room := rooms[dept.Get()]
			field := func(id, label string, value *core.Signal[string]) core.Node {
				return row(core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(156)}, Children: []core.Node{text(label)}}, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(90)}, Children: []core.Node{motion.Input{TestID: "studio-ops-" + id, LabelFunc: func() string { return label }, Value: value.Get, OnChange: value.Set}}})
			}
			box.Children = append(box.Children,
				field("monthly", locales.StudioDeskMonthly(cx), monthly), field("daily", locales.StudioDeskTurnLimit(cx), turns),
				row(button("prev", "‹", func() { dept.Set((dept.Get() + len(rooms) - 1) % len(rooms)) }), text(fmt.Sprintf("%s   $%.4f", roomName(room, 0), op.Ledger.Departments[room].USD)), button("next", "›", func() { dept.Set((dept.Get() + 1) % len(rooms)) })),
				field("room-"+room, locales.StudioDeskDepartmentLimit(cx), budgets[room]), text(locales.StudioDeskLimitsHint(cx)), button("save", locales.StudioDeskApplyLimits(cx), save))
			return box
		}
		entries := d.entries(current, selected)
		if current == 1 {
			if p := selected(); p.ID != "" {
				box.Children = append(box.Children, row(text(p.Name), button("issues", locales.StudioDeskIssues(cx), func() { notice.Set(""); scan(true) })))
			}
		}
		if current == 2 {
			box.Children = append(box.Children, motion.Input{TestID: "studio-ops-search", PlaceholderFunc: func() string { return locales.StudioDeskLookup(cx) }, LabelFunc: func() string { return locales.StudioDeskLookup(cx) }, Value: query.Get, OnChange: query.Set})
		}
		box.Children = append(box.Children, core.Dynamic(func(cx *core.Scope) core.Node {
			var lines []core.Node
			for i, f := range entries {
				room := roomName(f.Room, 0)
				if current == 2 && !strings.Contains(strings.ToLower(f.Title+" "+f.Detail+" "+room+" "+f.Lead), strings.ToLower(strings.TrimSpace(query.Get()))) {
					continue
				}
				id := strconv.Itoa(i)
				actions := []core.Node{button("item-"+id, room+" · "+agendaLabel(cx, f.Kind), func() { show(find(f.ItemID)) })}
				if f.ItemID == "" {
					actions = nil
				}
				if f.Kind == "feedback" || f.Kind == "blocked" || f.Kind == "issue" || f.Kind == "todo" {
					actions = append(actions, button("draft-"+id, locales.StudioDeskCreateDraft(cx), func() {
						if saveDraft(f) {
							notice.Set(locales.StudioDeskDraftCreated(cx))
						}
					}))
				}
				if f.Kind == "release" {
					actions = append(actions, button("zip-"+id, locales.StudioDeskArchiveZip(cx), func() {
						d.pack(game, find(f.ItemID))
					}))
				}
				lines = append(lines, row(actions...), theme.Textf(func() string { return f.Title }, 13, ui.Medium, colors.Muted))
				if f.Detail != "" {
					lines = append(lines, text(f.Detail))
				}
			}
			if len(lines) == 0 {
				if current == 2 {
					return text(locales.StudioDeskNoMatches(cx))
				}
				return text(locales.StudioDeskIdle(cx))
			}
			return core.View{Style: core.Style{Gap: 6}, Children: lines}
		}))
		return box
	})
}
