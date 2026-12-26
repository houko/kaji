package orders

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CompanyOperationsPhone is the company's operations as a page: what the month cost, and the standup, inbox, library and limits as rows that open in its place.
func CompanyOperationsPhone(cx *core.Scope, app *state.AppState, game *state.StudioState, roomName func(string, int) string, find func(string) protocol.BotItem, show func(protocol.BotItem), selected func() protocol.Project, saveDraft func(protocol.StudioFinding) bool, back func()) core.Node {
	const overview, inbox, library, limits = -1, 1, 2, 3
	colors := phone.ColorsOf(cx)
	d := companydata.NewOperationsDesk(cx, game, selected)
	d.Refresh()
	part := core.NewSignal(cx, overview)
	labels := []func(*core.Scope) string{locales.StudioDeskStandup, locales.StudioDeskInbox, locales.StudioDeskLibrary, locales.StudioDeskCeilings}
	icons := []phone.Icon{lucide.ListChecks, lucide.Inbox, lucide.LibraryBig, lucide.Gauge}
	phone.InPage(cx, func() bool { return part.Get() != overview }, func() {
		d.Notice.Set("")
		part.Set(overview)
	})
	off := func() bool { return d.Busy.Get() || !phone.Online(app) }
	say := func(text func(*core.Scope) string) func() string { return func() string { return text(cx) } }
	inset := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 14, Padding: core.Symmetric(12, phone.Inset)}, Children: children}
	}
	// The answers of the host replace what was read before, so the page is built again when one arrives.
	page := core.Dynamic(func(cx *core.Scope) core.Node {
		current := part.Get()
		loading := d.Busy.Get()
		if d.Tab.Get() < 0 {
			if !loading {
				return core.View{}
			}
			return core.View{Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Faint}}}
		}
		op := &d.Op
		notice := core.Show{When: func() bool { return d.Notice.Get() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{TestID: "studio-ops-notice", Style: core.Style{Padding: core.Symmetric(10, phone.Inset)}, Children: []core.Node{phone.Label(d.Notice.Get, phone.TypeBody, colors.Muted, 0)}}
		}}
		switch current {
		case overview:
			total := op.Ledger.Total
			fact := func(label, value string) core.Node {
				return phone.OrderFact(cx, "", func() string { return label }, func() string { return value })
			}
			facts := []core.Node{
				fact(locales.PhOpsMonthSpend(cx), fmt.Sprintf("$%.4f", total.USD)),
				fact(locales.StudioDeskLedgerToday(cx), strconv.Itoa(op.Ledger.Days[op.Today])),
				fact(locales.StudioDeskUnpriced(cx), strconv.Itoa(total.Unpriced)),
			}
			if op.Practice {
				title := locales.StudioDeskDailyPractice(cx, fmt.Sprintf("%02d:00", op.Profile.PracticeHour))
				if op.Limits.PracticePaused {
					title = locales.StudioDeskPracticePaused(cx)
				}
				facts = append(facts, phone.OrderSwitch{TestID: "studio-ops-practice", Text: func() string { return title }, On: func() bool { return !op.Limits.PracticePaused }, Disabled: off, OnChange: func(on bool) {
					v := op.Limits
					v.PracticePaused = !on
					d.Apply(v, "")
				}})
			}
			var rows []core.Node
			for i, label := range labels {
				count := func() string { return "" }
				if n := len(op.Attention); i == inbox && n > 0 {
					count = func() string { return strconv.Itoa(n) }
				}
				rows = append(rows, phone.OrderAction{TestID: "studio-ops-" + strconv.Itoa(i), Icon: icons[i], Text: say(label), Value: count, Push: true, OnPress: func() {
					d.Notice.Set("")
					part.Set(i)
					if i == inbox {
						d.Scan(false)
					}
				}})
			}
			return phone.Column("studio-ops-panel", notice, core.View{Style: core.Style{Gap: 10, Padding: core.Edges{Top: 6}}, Children: []core.Node{phone.Card(cx, "", facts...), phone.Card(cx, "", rows...)}})
		case limits:
			amount := func(id string, label, hint func() string, value *core.Signal[string]) core.Node {
				return phone.OrderField{TestID: "studio-ops-" + id, Label: label, Hint: hint, Value: value.Get, OnChange: value.Set, Number: true}
			}
			fields := []core.Node{amount("monthly", say(locales.StudioDeskMonthly), nil, d.Monthly), amount("daily", say(locales.StudioDeskTurnLimit), say(locales.StudioDeskLimitsHint), d.Turns)}
			var departments []core.Node
			for _, room := range companydata.OperationsRooms {
				departments = append(departments, amount("room-"+room, func() string { return roomName(room, 0) }, func() string {
					if spent := op.Ledger.Departments[room].USD; spent > 0 {
						return fmt.Sprintf("%s   $%.4f", op.Ledger.Month, spent)
					}
					return ""
				}, d.Budgets[room]))
			}
			return core.View{Style: phone.Fill, Children: []core.Node{
				phone.Column("studio-ops-panel", inset(fields...), phone.SectionHeader(cx, say(locales.StudioDeskDepartmentLimit), nil), inset(departments...)),
				notice,
				phone.Dock(cx, phone.Button{TestID: "studio-ops-save", Kind: phone.Primary, Grow: true, Text: say(locales.StudioDeskApplyLimits), Busy: d.Busy.Get, Disabled: func() bool { return !phone.Online(app) }, OnPress: d.Save}),
			}}
		}
		kids := []core.Node{notice}
		if p := selected(); current == inbox && p.ID != "" {
			kids = append(kids, phone.Card(cx, "", phone.OrderAction{TestID: "studio-ops-issues", Icon: lucide.CircleDot, Text: say(locales.StudioDeskIssues), Value: func() string { return p.Name }, Disabled: off, OnPress: func() { d.Notice.Set(""); d.Scan(true) }}))
		}
		if current == library {
			kids = append(kids, inset(phone.Field{TestID: "studio-ops-search", Placeholder: say(locales.StudioDeskLookup), Value: d.Query.Get, OnChange: d.Query.Set}))
		}
		kids = append(kids, core.Dynamic(func(cx *core.Scope) core.Node {
			var rows []core.Node
			query := ""
			if current == library {
				query = strings.ToLower(strings.TrimSpace(d.Query.Get()))
			}
			for i, f := range d.Entries(current, selected) {
				if query == "" || strings.Contains(strings.ToLower(f.Title+" "+f.Detail+" "+roomName(f.Room, 0)+" "+f.Lead), query) {
					rows = append(rows, operationsRow(cx, d, game, i, f, roomName(f.Room, 0), find, show, saveDraft, off), phone.Hairline(cx, phone.Inset))
				}
			}
			if len(rows) == 0 {
				empty := locales.StudioDeskIdle
				if current == library {
					empty = locales.StudioDeskNoMatches
				}
				return inset(phone.Label(say(empty), phone.TypeBody, colors.Muted, 0))
			}
			return core.View{Children: rows}
		}))
		return phone.Column("studio-ops-panel", kids...)
	})
	return core.View{TestID: "studio-ops-page", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string {
			if i := part.Get(); i != overview {
				return labels[i](cx)
			}
			return locales.PhWorkOperations(cx)
		}, back, phone.IconButton{TestID: "studio-ops-refresh", Icon: lucide.RefreshCw, Size: 20, Label: say(locales.UsageRefresh), Disabled: off, OnPress: d.Refresh}),
		page,
	}}
}

// operationsRow is a finding: what it is about, the department and kind it came from, and what can be done with it. One about a mission opens it.
func operationsRow(cx *core.Scope, d *companydata.OperationsDesk, game *state.StudioState, index int, f protocol.StudioFinding, room string, find func(string) protocol.BotItem, show func(protocol.BotItem), saveDraft func(protocol.StudioFinding) bool, off func() bool) core.Node {
	colors, id := phone.ColorsOf(cx), strconv.Itoa(index)
	from := companydata.AgendaLabel(cx, f.Kind)
	if room != "" {
		from = room + " · " + from
	}
	lines := []core.Node{phone.Label(func() string { return f.Title }, phone.TypeName, colors.Text, 3), phone.Label(func() string { return from }, phone.TypeMeta, colors.Faint, 1)}
	if f.Detail != "" {
		lines = append(lines, phone.Label(func() string { return f.Detail }, phone.TypeBody, colors.Muted, 4))
	}
	style := core.Style{Gap: 2, Padding: core.Symmetric(11, phone.Inset)}
	line := core.Node(core.View{Style: style, Children: lines})
	if f.ItemID != "" {
		line = phone.OrderPress(cx, "studio-ops-item-"+id, func() string { return f.Title + ", " + from }, style, func() { show(find(f.ItemID)) }, lines...)
	}
	kids := []core.Node{line}
	button := func(id string, text func(*core.Scope) string, press func()) {
		kids = append(kids, core.View{Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 11}}, Children: []core.Node{
			phone.Button{TestID: id, Text: func() string { return text(cx) }, Disabled: off, OnPress: press},
		}})
	}
	switch f.Kind {
	case "feedback", "blocked", "issue", "todo":
		button("studio-ops-draft-"+id, locales.StudioDeskCreateDraft, func() {
			if saveDraft(f) {
				d.Notice.Set(locales.StudioDeskDraftCreated(cx))
			}
		})
	case "release":
		button("studio-ops-zip-"+id, locales.StudioDeskArchiveZip, func() { d.Pack(game, find(f.ItemID)) })
	}
	return core.View{Children: kids}
}
