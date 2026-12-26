package screens

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func companyOperations(cx *core.Scope, game *state.StudioState, roomName func(string, int) string, find func(string) protocol.BotItem, show func(protocol.BotItem), selected func() protocol.Project, saveDraft func(protocol.StudioFinding) bool) core.Node {
	colors := ui.ColorsOf(cx)
	d := companydata.NewOperationsDesk(cx, game, selected)
	tab, dept, busy, query, notice, monthly, turns, budgets, rooms := d.Tab, d.Dept, d.Busy, d.Query, d.Notice, d.Monthly, d.Turns, d.Budgets, companydata.OperationsRooms
	scan, refresh, apply, save := d.Scan, d.Refresh, d.Apply, d.Save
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
		op := &d.Op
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
		entries := d.Entries(current, selected)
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
				actions := []core.Node{button("item-"+id, room+" · "+companydata.AgendaLabel(cx, f.Kind), func() { show(find(f.ItemID)) })}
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
						d.Pack(game, find(f.ItemID))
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
