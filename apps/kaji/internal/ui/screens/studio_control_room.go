package screens

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type controlSummary struct {
	Total        int
	Working      int
	Attention    int
	Error        int
	Idle         int
	ByFloor      [protocol.StudioFloors]int
	AlertByFloor [protocol.StudioFloors]int
}

func controlStatusColor(st companydata.ControlStatus) core.Color {
	switch st {
	case companydata.CtrlWorking:
		return core.RGB(0x46f0c8)
	case companydata.CtrlThinking:
		return core.RGB(0xb995ff)
	case companydata.CtrlAttention:
		return core.RGB(0xffb648)
	case companydata.CtrlError:
		return core.RGB(0xff6b60)
	case companydata.CtrlCelebrating:
		return core.RGB(0xffe066)
	default:
		return core.RGB(0x8a94aa)
	}
}

func controlStatusLabel(cx *core.Scope, st companydata.ControlStatus) string {
	switch st {
	case companydata.CtrlWorking:
		return locales.StudioWorking(cx)
	case companydata.CtrlThinking:
		return locales.StudioControlThinking(cx)
	case companydata.CtrlAttention:
		return locales.StudioControlAttention(cx)
	case companydata.CtrlError:
		return locales.StudioControlError(cx)
	case companydata.CtrlCelebrating:
		return locales.StudioControlCelebrating(cx)
	default:
		return locales.StudioIdle(cx)
	}
}

// ControlWaitText is why the employee waits. A session's snapshot carries a code such as "finished" rather than a sentence, which is named in the app's language.
func ControlWaitText(cx *core.Scope, reason string) string {
	switch protocol.AttentionKind(reason) {
	case protocol.AttentionFinished:
		return locales.AttentionReady(cx)
	case protocol.AttentionError:
		return locales.AttentionFailed(cx)
	case protocol.AttentionPermission:
		return locales.AttentionNeedsPermission(cx)
	}
	return state.ErrorText(cx, reason)
}

func controlStatusSeat(st companydata.ControlStatus) string {
	switch st {
	case companydata.CtrlWorking:
		return studio.SeatWorking
	case companydata.CtrlThinking:
		return studio.SeatThinking
	case companydata.CtrlAttention:
		return studio.SeatAttention
	case companydata.CtrlError:
		return studio.SeatError
	case companydata.CtrlCelebrating:
		return studio.SeatCelebrating
	default:
		return studio.SeatIdle
	}
}

// enrichFloorStatuses populates Crew.SeatStatuses and Crew.Working for every occupied seat across all 12 rooms.
func enrichFloorStatuses(floor *[12]studio.Crew, items []protocol.BotItem, sessions []protocol.SessionSnapshot, now time.Time) {
	if floor == nil {
		return
	}
	sessionByID := make(map[string]*protocol.SessionSnapshot, len(sessions))
	for i := range sessions {
		sessionByID[sessions[i].ID] = &sessions[i]
	}
	itemByID := make(map[string]*protocol.BotItem, len(items))
	for i := range items {
		itemByID[items[i].ID] = &items[i]
	}
	for i := range floor {
		c := &floor[i]
		for n := range 4 {
			if c.Names[n] == "" {
				c.SeatStatuses[n] = ""
				c.Working[n] = false
				continue
			}
			var it *protocol.BotItem
			if c.Job != "" {
				it = itemByID[c.Job]
			}
			var ag *protocol.SessionSnapshot
			if key := c.Keys[n]; key != "" {
				ag = sessionByID[key]
			}
			if ag == nil && it != nil && n == 0 && it.SessionID != "" {
				ag = sessionByID[it.SessionID]
			}
			if ag == nil && it != nil && it.Studio != nil && c.Employees[n] != "" {
				for _, task := range it.Studio.Tasks {
					if task.EmployeeID == c.Employees[n] && task.SessionID != "" {
						if found := sessionByID[task.SessionID]; found != nil {
							ag = found
							break
						}
					}
				}
			}
			st, _ := companydata.ClassifyMissionSeatStatus(it, n, c.Employees[n], ag, now)
			if st == companydata.CtrlIdle {
				switch {
				case c.Phase == "stopped":
					st = companydata.CtrlError
				case c.NeedsYou && n == 0:
					st = companydata.CtrlAttention
				case (c.Phase == "planning" || c.Phase == "reviewing" || c.Phase == "checking") && (c.Active == n || n == 0):
					st = companydata.CtrlThinking
				case c.Working[n] || (c.Phase == "building" && c.Active == n):
					st = companydata.CtrlWorking
				}
			}
			c.SeatStatuses[n] = controlStatusSeat(st)
			c.Working[n] = st == companydata.CtrlWorking
		}
	}
}

func summarizeControlRoster(list []companydata.ControlEmployee) controlSummary {
	var s controlSummary
	s.Total = len(list)
	for _, e := range list {
		if e.Level >= 0 && e.Level < len(s.ByFloor) {
			s.ByFloor[e.Level]++
		}
		switch e.Status {
		case companydata.CtrlWorking, companydata.CtrlThinking:
			s.Working++
		case companydata.CtrlAttention:
			s.Attention++
			if e.Level >= 0 && e.Level < len(s.AlertByFloor) {
				s.AlertByFloor[e.Level]++
			}
		case companydata.CtrlError:
			s.Error++
			if e.Level >= 0 && e.Level < len(s.AlertByFloor) {
				s.AlertByFloor[e.Level]++
			}
		default:
			s.Idle++
		}
	}
	return s
}

func filterControlRoster(list []companydata.ControlEmployee, floorFilter int, statusFilter string) []companydata.ControlEmployee {
	out := make([]companydata.ControlEmployee, 0, len(list))
	for _, e := range list {
		if floorFilter >= 0 && e.Level != floorFilter {
			continue
		}
		switch statusFilter {
		case "working":
			if e.Status != companydata.CtrlWorking && e.Status != companydata.CtrlThinking {
				continue
			}
		case "attention":
			if e.Status != companydata.CtrlAttention && e.Status != companydata.CtrlError {
				continue
			}
		case "idle":
			if e.Status != companydata.CtrlIdle && e.Status != companydata.CtrlCelebrating {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func studioControlRoomOverlay(cx *core.Scope, deps companydata.ControlRoomDeps) core.Node {
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, deps.ExitControl)
	d := companydata.NewControlDesk(cx, deps)
	statusFilter, allFloors, bottomTab := d.StatusFilter, d.AllFloors, d.BottomTab
	roster, selectEmployee, clearSelection, sendBroadcast := d.Roster, d.SelectEmployee, d.ClearSelection, d.SendBroadcast
	dispatchText, broadcastText, sendGlobalDispatch := d.DispatchText, d.BroadcastText, d.SendGlobalDispatch
	gold, teal, white, muted := companydata.CtrlGold, companydata.CtrlTeal, companydata.CtrlWhite, companydata.CtrlMuted
	glass := core.RGBA(0x09162a, .91)
	cardBg := core.RGBA(0x132642, .88)

	return core.Dynamic(func(cx *core.Scope) core.Node {
		win := cx.Env().Window()
		compact := win.Width < 1040
		top := max(14, cx.Env().TitleBar().Top+4)
		list := roster()
		sum := summarizeControlRoster(list)
		curFloor := deps.FloorIndex.Get()
		numFloors := deps.Floors()

		// Find currently selected employee (if any).
		var selectedEmp *companydata.ControlEmployee
		selID := deps.SelectedID.Get()
		focusRm := deps.FocusRoom.Get()
		focusSt := deps.FocusSeat.Get()
		for i := range list {
			if selID != "" && list[i].ID == selID {
				selectedEmp = &list[i]
				break
			}
		}
		if selectedEmp == nil && focusRm != "" {
			for i := range list {
				if list[i].Level == curFloor && list[i].Room == focusRm && (focusSt < 0 || list[i].Seat == focusSt) {
					selectedEmp = &list[i]
					break
				}
			}
		}

		// --- 1. Top Tactical Telemetry Bar ---
		pill := func(id string, dot core.Color, label string, active bool, onPress func()) core.Node {
			bg := core.RGBA(0x182c4a, .85)
			border := core.RGBA(0xffffff, .10)
			if active {
				bg = ui.Alpha(dot, .22)
				border = ui.Alpha(dot, .75)
			}
			return motion.Button{
				TestID:    id,
				LabelFunc: func() string { return label },
				OnPress:   func(core.PressEvent) { onPress() },
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          6,
					Height:       core.Pt(28),
					Padding:      core.Symmetric(0, 10),
					CornerRadius: 14,
					Background:   bg,
					BorderWidth:  1,
					BorderColor:  border,
				},
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: dot}},
					theme.Text(label, 12, ui.Semibold, white),
				},
			}
		}

		topChildren := []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(0, 6)}, Children: []core.Node{
				theme.Icon(lucide.Radio, 16, teal),
				theme.Textf(func() string { return locales.StudioControlRoom(cx) }, 14, ui.Semibold, gold),
			}},
			pill("studio-ctrl-stat-working", controlStatusColor(companydata.CtrlWorking), fmt.Sprintf("%s %d", locales.StudioWorking(cx), sum.Working), statusFilter.Get() == "working", func() {
				if statusFilter.Get() == "working" {
					statusFilter.Set("all")
				} else {
					statusFilter.Set("working")
				}
			}),
			pill("studio-ctrl-stat-attention", controlStatusColor(companydata.CtrlAttention), fmt.Sprintf("%s %d", locales.StudioControlAttention(cx), sum.Attention), statusFilter.Get() == "attention", func() {
				if statusFilter.Get() == "attention" {
					statusFilter.Set("all")
				} else {
					statusFilter.Set("attention")
				}
			}),
		}
		if sum.Error > 0 || !compact {
			topChildren = append(topChildren, pill("studio-ctrl-stat-error", controlStatusColor(companydata.CtrlError), fmt.Sprintf("%s %d", locales.StudioControlError(cx), sum.Error), statusFilter.Get() == "attention", func() {
				statusFilter.Set("attention")
			}))
		}
		if !compact {
			topChildren = append(topChildren, pill("studio-ctrl-stat-idle", controlStatusColor(companydata.CtrlIdle), fmt.Sprintf("%s %d", locales.StudioIdle(cx), sum.Idle), statusFilter.Get() == "idle", func() {
				if statusFilter.Get() == "idle" {
					statusFilter.Set("all")
				} else {
					statusFilter.Set("idle")
				}
			}))
		}

		// Instant 1F-5F floor switcher pills.
		floorPills := make([]core.Node, 0, numFloors)
		for lvl := range numFloors {
			l := lvl
			active := l == curFloor
			bg := core.RGBA(0x162945, .85)
			fg := muted
			if active {
				bg = gold()
				fg = func() core.Color { return core.RGB(0x0b1a31) }
			}
			kids := []core.Node{theme.Text(fmt.Sprintf("%dF", l+1), 12, ui.Semibold, fg)}
			if sum.AlertByFloor[l] > 0 {
				kids = append(kids, core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: core.RGB(0xff6b60)}})
			}
			floorPills = append(floorPills, motion.Button{
				TestID:    fmt.Sprintf("studio-ctrl-floor-%d", l+1),
				LabelFunc: func() string { return fmt.Sprintf("%dF", l+1) },
				OnPress: func(core.PressEvent) {
					deps.FloorIndex.Set(l)
					clearSelection()
				},
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          4,
					Height:       core.Pt(26),
					Padding:      core.Symmetric(0, 9),
					CornerRadius: 13,
					Background:   bg,
				},
				Children: kids,
			})
		}
		topChildren = append(topChildren,
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(0, 4)}, Children: floorPills},
			motion.Button{
				TestID:    "studio-ctrl-overview",
				LabelFunc: func() string { return locales.StudioControlOverview(cx) },
				OnPress:   func(core.PressEvent) { clearSelection() },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(28), Padding: core.Symmetric(0, 9), CornerRadius: 12, Background: core.RGBA(0x182c4a, .85)},
				Children:  []core.Node{theme.Icon(lucide.Maximize2, 13, teal), theme.Textf(func() string { return locales.StudioControlOverview(cx) }, 12, ui.Medium, white)},
			},
			motion.IconButton{TestID: "studio-ctrl-exit", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: deps.ExitControl},
		)

		topBar := core.View{
			TestID: "studio-ctrl-topbar",
			Style:  core.Style{Position: core.Absolute, Top: core.Pt(top), Left: core.Pt(14), Right: core.Pt(14), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Direction:    core.Row,
						Wrap:         core.Wrap,
						AlignItems:   core.AlignCenter,
						Gap:          6,
						Padding:      core.Symmetric(7, 10),
						CornerRadius: 18,
						Background:   glass,
						BorderWidth:  1,
						BorderColor:  core.RGBA(0x77e6cc, .24),
					},
					Children: topChildren,
				},
			},
		}

		// --- 2. Left Tactical Employee Roster Rail ---
		floorScope := -1
		if !allFloors.Get() {
			floorScope = curFloor
		}
		filtered := filterControlRoster(list, floorScope, statusFilter.Get())

		filterTab := func(id, value, label string) core.Node {
			active := statusFilter.Get() == value
			bg := core.RGBA(0xffffff, .05)
			fg := muted
			if active {
				bg = core.RGBA(0x77e6cc, .20)
				fg = teal
			}
			return motion.Button{
				TestID:    id,
				LabelFunc: func() string { return label },
				OnPress:   func(core.PressEvent) { statusFilter.Set(value) },
				Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 9, Background: bg},
				Children:  []core.Node{theme.Text(label, 11.5, ui.Semibold, fg)},
			}
		}

		rosterRows := make([]core.Node, 0, len(filtered))
		for _, emp := range filtered {
			e := emp
			isSel := selectedEmp != nil && selectedEmp.ID == e.ID
			dot := controlStatusColor(e.Status)
			rowBg := cardBg
			rowBorder := core.RGBA(0xffffff, .08)
			if isSel {
				rowBg = core.RGBA(0x18385c, .96)
				rowBorder = core.RGB(0x5ef2d6)
			} else if e.Status == companydata.CtrlError {
				rowBorder = core.RGBA(0xff6b60, .48)
			} else if e.Status == companydata.CtrlAttention {
				rowBorder = core.RGBA(0xffb648, .48)
			}
			loc := fmt.Sprintf("%dF · %s", e.Level+1, deps.RoomName(e.Room, e.Level))
			if e.Standalone {
				loc = locales.StudioControlStandalone(cx)
			}
			sub := ControlWaitText(cx, e.WaitReason)
			if sub == "" {
				sub = e.TaskLabel
			}
			if sub == "" {
				sub = e.Role
			}
			rowKids := []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7}, Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Background: dot}},
					core.Text{Content: e.Name, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(white)},
					core.View{Style: core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 6, Background: ui.Alpha(dot, .16)}, Children: []core.Node{
						theme.Text(controlStatusLabel(cx, e.Status), 10.5, ui.Semibold, func() core.Color { return dot }),
					}},
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
					theme.Text(loc, 11, ui.Medium, gold),
					core.Text{Content: sub, MaxLines: 1, Style: core.Style{FontSize: 11, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(muted)},
				}},
			}
			rosterRows = append(rosterRows, motion.Button{
				TestID:    "studio-ctrl-emp-" + e.ID,
				LabelFunc: func() string { return e.Name },
				OnPress:   func(core.PressEvent) { selectEmployee(e) },
				Style: core.Style{
					Gap:          4,
					Padding:      core.Symmetric(8, 10),
					CornerRadius: 12,
					Background:   rowBg,
					BorderWidth:  1,
					BorderColor:  rowBorder,
				},
				Children: rowKids,
			})
		}
		if len(rosterRows) == 0 {
			rosterRows = append(rosterRows, core.View{Style: core.Style{Padding: core.All(14), AlignItems: core.AlignCenter}, Children: []core.Node{
				theme.Textf(func() string { return locales.StudioControlNoStaff(cx) }, 12, ui.Medium, muted),
			}})
		}

		railW := core.Points(272)
		if compact {
			railW = 236
		}
		leftRail := core.View{
			TestID: "studio-ctrl-roster",
			Style: core.Style{
				Position:     core.Absolute,
				Left:         core.Pt(14),
				Top:          core.Pt(top + 56),
				Bottom:       core.Pt(86),
				Width:        core.Pt(railW),
				Padding:      core.All(10),
				Gap:          8,
				CornerRadius: 16,
				Background:   glass,
				BorderWidth:  1,
				BorderColor:  core.RGBA(0xffffff, .12),
				Overflow:     core.Hidden,
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
					filterTab("studio-ctrl-filter-all", "all", locales.StudioControlAll(cx)),
					filterTab("studio-ctrl-filter-working", "working", locales.StudioWorking(cx)),
					filterTab("studio-ctrl-filter-attention", "attention", locales.StudioControlAttention(cx)),
					filterTab("studio-ctrl-filter-idle", "idle", locales.StudioIdle(cx)),
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					theme.Text(fmt.Sprintf("%d / %d", len(filtered), sum.Total), 11.5, ui.Semibold, muted),
					motion.Button{
						TestID: "studio-ctrl-floor-scope",
						LabelFunc: func() string {
							if allFloors.Get() {
								return locales.StudioControlAllFloors(cx)
							}
							return locales.StudioControlThisFloor(cx)
						},
						OnPress: func(core.PressEvent) { allFloors.Set(!allFloors.Get()) },
						Style:   core.Style{Padding: core.Symmetric(3, 8), CornerRadius: 8, Background: core.RGBA(0xffffff, .08)},
						Children: []core.Node{theme.Textf(func() string {
							if allFloors.Get() {
								return locales.StudioControlAllFloors(cx)
							}
							return locales.StudioControlThisFloor(cx)
						}, 11, ui.Semibold, teal)},
					},
				}},
				core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Gap: 6}, Children: rosterRows},
				}},
			},
		}

		// --- 3. Right Inline Employee Command Card ---
		var rightCard core.Node
		if selectedEmp != nil {
			emp := *selectedEmp
			dot := controlStatusColor(emp.Status)
			cardKids := []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 5, Background: dot}},
					core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
						core.Text{Content: emp.Name, MaxLines: 1, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(white)},
						theme.Text(fmt.Sprintf("%dF · %s  ·  %s", emp.Level+1, deps.RoomName(emp.Room, emp.Level), controlStatusLabel(cx, emp.Status)), 11.5, ui.Medium, func() core.Color { return dot }),
					}},
					motion.IconButton{TestID: "studio-ctrl-card-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: clearSelection},
				}},
			}
			if emp.TaskLabel != "" {
				cardKids = append(cardKids, core.View{Style: core.Style{Padding: core.Symmetric(7, 9), CornerRadius: 10, Background: core.RGBA(0xffffff, .05)}, Children: []core.Node{
					core.Text{Content: emp.TaskLabel, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(muted)},
				}})
			}

			for _, part := range []core.Node{d.Permission(cx, emp), d.Question(cx, emp), d.Command(cx, emp), d.Actions(cx, emp), d.Reassign(cx, emp)} {
				if part != nil {
					cardKids = append(cardKids, part)
				}
			}

			cardW := core.Points(316)
			if compact {
				cardW = 280
			}
			rightCard = core.View{
				TestID: "studio-ctrl-command-card",
				Style: core.Style{
					Position:     core.Absolute,
					Right:        core.Pt(14),
					Top:          core.Pt(top + 56),
					MaxHeight:    core.Pt(max(240, win.Height-170)),
					Width:        core.Pt(cardW),
					Padding:      core.All(12),
					Gap:          10,
					CornerRadius: 16,
					Background:   glass,
					BorderWidth:  1,
					BorderColor:  core.RGBA(0x5ef2d6, .32),
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
						core.View{Style: core.Style{Gap: 10}, Children: cardKids},
					}},
				},
			}
		}

		// --- 4. Bottom Global Dispatch & Broadcast Deck ---
		tabBtn := func(id, value string, icon func() *core.SVG, label string) core.Node {
			active := bottomTab.Get() == value
			bg := core.RGBA(0xffffff, .05)
			fg := muted
			if active {
				bg = core.RGBA(0xffda88, .18)
				fg = gold
			}
			return motion.Button{
				TestID:    id,
				LabelFunc: func() string { return label },
				OnPress:   func(core.PressEvent) { bottomTab.Set(value) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 10, Background: bg},
				Children:  []core.Node{theme.Icon(icon, 14, fg), theme.Text(label, 12, ui.Semibold, fg)},
			}
		}

		var deckBody []core.Node
		if bottomTab.Get() == "broadcast" {
			deckBody = []core.Node{
				motion.Input{
					TestID:          "studio-ctrl-broadcast-input",
					Value:           broadcastText.Get,
					OnChange:        broadcastText.Set,
					OnSubmit:        func(string) { sendBroadcast(false) },
					PlaceholderFunc: func() string { return locales.StudioControlBroadcastPlaceholder(cx) },
					Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
				},
				motion.Button{
					TestID:    "studio-ctrl-broadcast-send",
					LabelFunc: func() string { return locales.StudioControlBroadcast(cx) },
					OnPress:   func(core.PressEvent) { sendBroadcast(false) },
					Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 12), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: gold()},
					Children:  []core.Node{theme.Icon(lucide.Megaphone, 14, func() core.Color { return core.RGB(0x0b1a31) }), theme.Textf(func() string { return locales.StudioControlBroadcast(cx) }, 12, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })},
				},
				motion.Button{
					TestID:    "studio-ctrl-summon",
					LabelFunc: func() string { return locales.StudioControlSummon(cx) },
					OnPress:   func(core.PressEvent) { sendBroadcast(true) },
					Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 11), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: core.RGBA(0x77e6cc, .18)},
					Children:  []core.Node{theme.Icon(lucide.Presentation, 14, teal), theme.Textf(func() string { return locales.StudioControlSummon(cx) }, 12, ui.Semibold, teal)},
				},
			}
		} else {
			deckBody = []core.Node{
				d.DispatchTarget(cx),
				motion.Input{
					TestID:          "studio-ctrl-dispatch-input",
					Value:           dispatchText.Get,
					OnChange:        dispatchText.Set,
					OnSubmit:        func(string) { sendGlobalDispatch() },
					PlaceholderFunc: func() string { return locales.StudioControlDispatchPlaceholder(cx) },
					Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
				},
				motion.Button{
					TestID:    "studio-ctrl-dispatch-send",
					LabelFunc: func() string { return locales.StudioControlDispatch(cx) },
					OnPress:   func(core.PressEvent) { sendGlobalDispatch() },
					Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 12), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: gold()},
					Children:  []core.Node{theme.Icon(lucide.Send, 14, func() core.Color { return core.RGB(0x0b1a31) }), theme.Textf(func() string { return locales.StudioControlDispatch(cx) }, 12, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })},
				},
			}
		}

		bottomBar := core.View{
			TestID: "studio-ctrl-bottom",
			Style:  core.Style{Position: core.Absolute, Bottom: core.Pt(14), Left: core.Pt(14), Right: core.Pt(14), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Width:        core.Pt(min(740, max(360, win.Width-40))),
						Padding:      core.Symmetric(8, 10),
						CornerRadius: 16,
						Background:   glass,
						BorderWidth:  1,
						BorderColor:  core.RGBA(0xffffff, .14),
					},
					Children: append([]core.Node{
						tabBtn("studio-ctrl-tab-dispatch", "dispatch", lucide.Send, locales.StudioControlDispatch(cx)),
						tabBtn("studio-ctrl-tab-broadcast", "broadcast", lucide.Megaphone, locales.StudioControlBroadcast(cx)),
					}, deckBody...),
				},
			},
		}

		layers := []core.Node{topBar, leftRail, bottomBar}
		if rightCard != nil {
			layers = append(layers, rightCard)
		}
		return core.View{
			TestID:   "studio-control-room-overlay",
			Style:    core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), PointerEvents: core.PointerEventsBoxNone},
			Children: layers,
		}
	})
}
