package company

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func AgendaLabel(cx *core.Scope, kind string) string {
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

// OperationsRooms are the departments with a budget of their own.
var OperationsRooms = []string{"product", "design", "engineering", "launch", "ops", "support", "data", "marketing", "meeting", "security"}

// OperationsDesk is what the company's operations read and change, for the office's panel and the phone's page.
type OperationsDesk struct {
	lifetime context.Context
	// tab is the open one of standup, inbox, library and limits, -1 for none.
	Tab, Dept      *core.Signal[int]
	Busy           *core.Signal[bool]
	Query, Notice  *core.Signal[string]
	Monthly, Turns *core.Signal[string]
	Budgets        map[string]*core.Signal[string]
	Op             protocol.StudioOperations
	todos, issues  []protocol.StudioFinding
	scanned        string
	Refresh, Save  func()
	Scan           func(forge bool)
	Apply          func(v protocol.StudioLimits, message string)
}

func NewOperationsDesk(cx *core.Scope, game *state.StudioState, selected func() protocol.Project) *OperationsDesk {
	lifetime := cx.Context()
	tab := core.NewSignal(cx, -1)
	busy := core.NewSignal(cx, false)
	query := core.NewSignal(cx, "")
	notice := core.NewSignal(cx, "")
	dept := core.NewSignal(cx, 0)
	monthly := core.NewSignal(cx, "")
	turns := core.NewSignal(cx, "")
	budgets := map[string]*core.Signal[string]{}
	for _, r := range OperationsRooms {
		budgets[r] = core.NewSignal(cx, "")
	}
	d := &OperationsDesk{lifetime: lifetime, Tab: tab, Dept: dept, Busy: busy, Query: query, Notice: notice, Monthly: monthly, Turns: turns, Budgets: budgets}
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
			d.Op = data
			monthly.Set(amount(d.Op.Limits.MonthlyUSD))
			turns.Set(amount(float64(d.Op.Limits.DailyTurns)))
			for room, field := range budgets {
				field.Set(amount(d.Op.Limits.Departments[room]))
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
				d.Op.Limits = limits
				notice.Set(message)
			}
		})
	}
	save := func() {
		v := d.Op.Limits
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
	d.Scan, d.Refresh, d.Apply, d.Save = scan, refresh, apply, save
	return d
}

// entries are the findings of a tab, with what the project's scan found while it is the inbox's project.
func (d *OperationsDesk) Entries(tab int, selected func() protocol.Project) []protocol.StudioFinding {
	switch tab {
	case 1:
		if p := selected(); p.ID != "" && p.ID == d.scanned {
			return append(append(append([]protocol.StudioFinding{}, d.Op.Attention...), d.issues...), d.todos...)
		}
		return d.Op.Attention
	case 2:
		return d.Op.Knowledge
	}
	return d.Op.Minutes
}

// pack exports a release's sources on the host and says where they went.
func (d *OperationsDesk) Pack(game *state.StudioState, it protocol.BotItem) {
	d.Busy.Set(true)
	d.Notice.Set("")
	game.Package(it, func(pkg protocol.StudioPackage, ok bool) {
		if d.lifetime.Err() != nil {
			return
		}
		d.Busy.Set(false)
		if ok {
			d.Notice.Set(fmt.Sprintf("%s · %d B", pkg.Path, pkg.Bytes))
		}
	})
}
