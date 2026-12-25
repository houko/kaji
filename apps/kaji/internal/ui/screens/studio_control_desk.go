package screens

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func ctrlGold() core.Color  { return core.RGB(0xffda88) }
func ctrlTeal() core.Color  { return core.RGB(0x77e6cc) }
func ctrlWhite() core.Color { return core.RGB(0xffffff) }
func ctrlMuted() core.Color { return core.RGB(0x9fb6d2) }

// controlDesk is the Central Control Room without its layout: the roster, the orders it sends and the parts of an employee's card. The desktop draws it over the 3D office (studioControlRoomOverlay) and the phone as a page (studioControlRoomPhone).
type controlDesk struct {
	deps controlRoomDeps

	statusFilter  *core.Signal[string]
	allFloors     *core.Signal[bool]
	commandText   *core.Signal[string]
	replyText     *core.Signal[string]
	bottomTab     *core.Signal[string] // "dispatch" | "broadcast"
	dispatchRoom  *core.Signal[string]
	dispatchText  *core.Signal[string]
	broadcastText *core.Signal[string]
	moveLevel     *core.Signal[int]
	moveRoom      *core.Signal[string]

	roster             func() []controlEmployee
	selectEmployee     func(controlEmployee)
	clearSelection     func()
	sendInlineCommand  func(controlEmployee)
	sendGlobalDispatch func()
	sendBroadcast      func(summonMeeting bool)
	// broadcastEnded learns whether the host took a broadcast's text, once for each of those it went to. It may be nil.
	broadcastEnded func(text string, taken bool)
	// dispatch gives order to its room in the chosen project, and runs sent once the host has it.
	dispatch func(order protocol.StudioOrder, beamKind string, sent func())
}

func newControlDesk(cx *core.Scope, deps controlRoomDeps) *controlDesk {
	d := &controlDesk{
		deps:          deps,
		statusFilter:  core.NewSignal(cx, "all"),
		allFloors:     core.NewSignal(cx, true),
		commandText:   core.NewSignal(cx, ""),
		replyText:     core.NewSignal(cx, ""),
		bottomTab:     core.NewSignal(cx, "dispatch"),
		dispatchRoom:  core.NewSignal(cx, "auto"),
		dispatchText:  core.NewSignal(cx, ""),
		broadcastText: core.NewSignal(cx, ""),
		moveLevel:     core.NewSignal(cx, -1),
		moveRoom:      core.NewSignal(cx, ""),
	}

	d.roster = core.NewMemoFunc(cx, func() []controlEmployee {
		return buildControlRoster(
			deps.game.Staff.Get(),
			deps.items(),
			deps.bots(),
			deps.app.Sessions.Get(),
			deps.house.Get(),
			deps.floors(),
			time.Now(),
		)
	}, func(a, b []controlEmployee) bool { return false }).Get

	d.selectEmployee = func(e controlEmployee) {
		if e.Level >= 0 && e.Level < deps.floors() && e.Level != deps.floorIndex.GetUntracked() {
			deps.floorIndex.Set(e.Level)
		}
		deps.selectedID.Set(e.ID)
		deps.focusRoom.Set(e.Room)
		deps.focusSeat.Set(e.Seat)
		d.moveLevel.Set(e.Level)
		d.moveRoom.Set(e.Room)
		d.replyText.Set("")
	}

	d.clearSelection = func() {
		deps.selectedID.Set("")
		deps.focusRoom.Set("")
		deps.focusSeat.Set(-1)
	}

	d.dispatch = func(order protocol.StudioOrder, beamKind string, sent func()) {
		order.Brief = strings.TrimSpace(order.Brief)
		if order.Brief == "" {
			return
		}
		order.ProjectID, order.Upper, order.Seats = deps.projectID(), order.Level > 0, deps.seatCount()
		starter := deps.defaultStarter(order.Room, order.Level)
		deps.emitBeam("@ceo", order.Room, -1, beamKind)
		deps.game.Dispatch(order, starter, func(protocol.BotItem) {
			if sent != nil {
				sent()
			}
			deps.app.NotifyInfo(locales.StudioControlSent(cx))
		})
	}

	d.sendInlineCommand = func(emp controlEmployee) {
		text := strings.TrimSpace(d.commandText.GetUntracked())
		if text == "" {
			return
		}
		plan := planControlCommand(emp, text)
		d.commandText.Set("")
		deps.emitBeam("@ceo", plan.Room, emp.Seat, plan.BeamKind)
		switch plan.Route {
		case routeSteer, routeSession:
			deps.game.CommandSession(plan.SessionID, plan.Text, plan.Route == routeSteer, func(ok bool) {
				if ok {
					deps.app.NotifyInfo(locales.StudioControlSent(cx))
				} else if deps.selectedID.GetUntracked() == emp.ID && d.commandText.GetUntracked() == "" {
					// What the host did not take goes back into the field.
					d.commandText.Set(text)
				}
			})
		case routeMissionNote:
			if it := deps.find(plan.MissionID); it.ID != "" {
				deps.game.ControlMission(it, protocol.StudioControl{Action: "note", Assignment: plan.Text})
				deps.app.NotifyInfo(locales.StudioControlSent(cx))
			}
		default:
			d.dispatch(protocol.StudioOrder{BotID: plan.BotID, Room: plan.Room, Level: plan.Level, Brief: plan.Text}, "dispatch", nil)
		}
	}

	d.sendGlobalDispatch = func() {
		brief := strings.TrimSpace(d.dispatchText.GetUntracked())
		if brief == "" {
			return
		}
		level := deps.floorIndex.GetUntracked()
		target := d.dispatchRoom.GetUntracked()
		if target == "" || target == "auto" {
			target = pickAutoDispatchRoom(d.roster(), level, deps.projectID() != "")
		}
		// The brief stays in the field until the host takes the order, so a dropped connection never loses it.
		d.dispatch(protocol.StudioOrder{Room: target, Level: level, Brief: brief}, "dispatch", func() {
			if strings.TrimSpace(d.dispatchText.GetUntracked()) == brief {
				d.dispatchText.Set("")
			}
		})
	}

	d.sendBroadcast = func(summonMeeting bool) {
		text := strings.TrimSpace(d.broadcastText.GetUntracked())
		if text == "" && !summonMeeting {
			return
		}
		if text == "" && summonMeeting {
			text = locales.StudioControlSummon(cx)
		}
		d.broadcastText.Set("")
		level := deps.floorIndex.GetUntracked()
		if summonMeeting {
			// Emit converging beams from active rooms into the meeting room.
			seenRooms := map[string]bool{}
			for _, e := range d.roster() {
				if e.Level == level && e.Room != "" && e.Room != "meeting" && !seenRooms[e.Room] {
					seenRooms[e.Room] = true
					deps.emitBeam(e.Room, "meeting", -1, "broadcast")
				}
			}
			deps.emitBeam("@ceo", "meeting", -1, "broadcast")
			d.dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: text}, "broadcast", nil)
			return
		}
		var ended func(bool)
		if d.broadcastEnded != nil {
			ended = func(taken bool) { d.broadcastEnded(text, taken) }
		}
		sent := 0
		seenMission := map[string]bool{}
		seenSession := map[string]bool{}
		for _, e := range d.roster() {
			if e.Status == ctrlIdle && !e.HasMission {
				continue
			}
			if e.SessionID != "" && !seenSession[e.SessionID] {
				seenSession[e.SessionID] = true
				deps.game.CommandSession(e.SessionID, text, e.Status == ctrlWorking || e.Status == ctrlThinking, ended)
				if e.Level == level {
					deps.emitBeam("@ceo", e.Room, e.Seat, "broadcast")
				}
				sent++
			} else if e.HasMission && e.MissionID != "" && e.MissionStatus != protocol.BotItemClosed && !seenMission[e.MissionID] {
				seenMission[e.MissionID] = true
				if it := deps.find(e.MissionID); it.ID != "" {
					deps.game.ControlMission(it, protocol.StudioControl{Action: "note", Assignment: text})
					if e.Level == level {
						deps.emitBeam("@ceo", e.Room, -1, "broadcast")
					}
					sent++
				}
			}
		}
		for _, g := range deps.app.Bots.Groups.GetUntracked() {
			if g.ID != "" {
				deps.game.BroadcastGroup(g.ID, text, ended)
				sent++
			}
		}
		if sent == 0 {
			// No active room yet — dispatch to the meeting room as an all-hands kickoff.
			deps.emitBeam("@ceo", "meeting", -1, "broadcast")
			var taken func()
			if ended != nil {
				ended(false)
				taken = func() { ended(true) }
			}
			d.dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: text}, "broadcast", taken)
			return
		}
		deps.app.NotifyInfo(locales.StudioControlBroadcastSent(cx))
	}
	return d
}

// permission answers the employee's first pending permission in place, nil when none waits.
func (d *controlDesk) permission(cx *core.Scope, emp controlEmployee) core.Node {
	if len(emp.Permissions) == 0 {
		return nil
	}
	perm := emp.Permissions[0]
	permTitle := nonEmptyStr(perm.Title, perm.ToolName)
	permDetail := nonEmptyStr(perm.Command, perm.FilePath, perm.Description)
	permKids := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			theme.Icon(lucide.ShieldCheck, 15, func() core.Color { return core.RGB(0xffb648) }),
			core.Text{Content: permTitle, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(ctrlWhite)},
		}},
	}
	if permDetail != "" {
		permKids = append(permKids, core.Text{Content: permDetail, MaxLines: 2, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(ctrlMuted)})
	}
	permKids = append(permKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
		motion.Button{
			TestID:    "studio-ctrl-perm-allow",
			LabelFunc: func() string { return locales.PermissionAllowOnce(cx) },
			OnPress: func(core.PressEvent) {
				d.deps.app.ResolvePermission(emp.SessionID, perm.ID, protocol.PermissionAllowOnce)
				d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
			},
			Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
			Children: []core.Node{theme.Icon(lucide.Check, 13, ctrlWhite), theme.Textf(func() string { return locales.PermissionAllowOnce(cx) }, 11.5, ui.Semibold, ctrlWhite)},
		},
		motion.Button{
			TestID:    "studio-ctrl-perm-always",
			LabelFunc: func() string { return locales.PermissionAllowAlways(cx) },
			OnPress: func(core.PressEvent) {
				d.deps.app.ResolvePermission(emp.SessionID, perm.ID, protocol.PermissionAllowAlways)
				d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
			},
			Style:    core.Style{Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: core.RGBA(0x46f0c8, .18)},
			Children: []core.Node{theme.Textf(func() string { return locales.PermissionAllowAlways(cx) }, 11.5, ui.Semibold, ctrlTeal)},
		},
		motion.Button{
			TestID:    "studio-ctrl-perm-deny",
			LabelFunc: func() string { return locales.PermissionDeny(cx) },
			OnPress: func(core.PressEvent) {
				d.deps.app.DenyPermission(emp.SessionID, perm.ID, "")
			},
			Style:    core.Style{Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: core.RGBA(0xff6b60, .20)},
			Children: []core.Node{theme.Icon(lucide.Ban, 13, func() core.Color { return core.RGB(0xff8e85) }), theme.Textf(func() string { return locales.PermissionDeny(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0xff8e85) })},
		},
	}})
	return core.View{
		TestID: "studio-ctrl-perm-card",
		Style: core.Style{
			Gap:          6,
			Padding:      core.All(10),
			CornerRadius: 12,
			Background:   core.RGBA(0xffb648, .10),
			BorderWidth:  1,
			BorderColor:  core.RGBA(0xffb648, .42),
		},
		Children: permKids,
	}
}

// question answers the employee's first pending question or plan in place, nil when none waits.
func (d *controlDesk) question(cx *core.Scope, emp controlEmployee) core.Node {
	if len(emp.Questions) == 0 {
		return nil
	}
	q := emp.Questions[0]
	qHeader := nonEmptyStr(q.Title, locales.StudioApprovals(cx))
	qBody := q.PlanText
	qKey := qHeader
	var opts []protocol.SessionQuestionOption
	if len(q.Questions) > 0 {
		qBody = q.Questions[0].Question
		qKey = nonEmptyStr(q.Questions[0].Header, q.Questions[0].Question)
		opts = q.Questions[0].Options
	}
	qKids := []core.Node{
		core.Text{Content: qHeader, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(ctrlGold)},
	}
	if qBody != "" {
		qKids = append(qKids, core.Text{Content: qBody, MaxLines: 3, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(ctrlWhite)})
	}
	if q.Kind == "plan" {
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
			motion.Button{
				TestID:    "studio-ctrl-plan-approve",
				LabelFunc: func() string { return locales.StudioControlApprovePlan(cx) },
				OnPress: func(core.PressEvent) {
					d.deps.app.AnswerQuestion(protocol.QuestionAnswerRequest{SessionID: emp.SessionID, QuestionID: q.ID, Approved: true})
					d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
				},
				Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 5, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
				Children: []core.Node{theme.Icon(lucide.CheckCheck, 14, ctrlWhite), theme.Textf(func() string { return locales.StudioControlApprovePlan(cx) }, 12, ui.Semibold, ctrlWhite)},
			},
		}})
	} else if len(opts) > 0 {
		var optNodes []core.Node
		for oi, o := range opts[:min(4, len(opts))] {
			opt := o
			optNodes = append(optNodes, motion.Button{
				TestID:    fmt.Sprintf("studio-ctrl-qopt-%d", oi),
				LabelFunc: func() string { return opt.Label },
				OnPress: func(core.PressEvent) {
					d.deps.app.AnswerQuestion(protocol.QuestionAnswerRequest{
						SessionID:  emp.SessionID,
						QuestionID: q.ID,
						Approved:   true,
						Answers:    map[string]string{qKey: opt.Label},
					})
					d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
				},
				Style:    core.Style{Padding: core.Symmetric(5, 10), MinHeight: core.Pt(26), JustifyContent: core.JustifyCenter, CornerRadius: 9, Background: core.RGBA(0x77e6cc, .18)},
				Children: []core.Node{theme.Text(opt.Label, 11.5, ui.Semibold, ctrlTeal)},
			})
		}
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 5}, Children: optNodes})
	} else {
		submitReply := func() {
			ans := strings.TrimSpace(d.replyText.GetUntracked())
			if ans == "" {
				return
			}
			d.replyText.Set("")
			d.deps.app.AnswerQuestion(protocol.QuestionAnswerRequest{
				SessionID:  emp.SessionID,
				QuestionID: q.ID,
				Approved:   true,
				Answers:    map[string]string{qKey: ans},
				Feedback:   ans,
			})
			d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
		}
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			motion.Input{TestID: "studio-ctrl-reply-input", Value: d.replyText.Get, OnChange: d.replyText.Set, OnSubmit: func(string) { submitReply() }, PlaceholderFunc: func() string { return locales.StudioControlReplyPlaceholder(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}},
			motion.Button{TestID: "studio-ctrl-reply-send", LabelFunc: func() string { return locales.StudioControlReply(cx) }, OnPress: func(core.PressEvent) { submitReply() }, Style: core.Style{Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 9, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: ctrlGold()}, Children: []core.Node{theme.Textf(func() string { return locales.StudioControlReply(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })}},
		}})
	}
	return core.View{
		TestID: "studio-ctrl-question-card",
		Style: core.Style{
			Gap:          6,
			Padding:      core.All(10),
			CornerRadius: 12,
			Background:   core.RGBA(0xb995ff, .12),
			BorderWidth:  1,
			BorderColor:  core.RGBA(0xb995ff, .42),
		},
		Children: qKids,
	}
}

// command is the direct command and steer input.
func (d *controlDesk) command(cx *core.Scope, emp controlEmployee) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
		motion.Input{
			TestID:          "studio-ctrl-cmd-input",
			Value:           d.commandText.Get,
			OnChange:        d.commandText.Set,
			OnSubmit:        func(string) { d.sendInlineCommand(emp) },
			PlaceholderFunc: func() string { return locales.StudioControlCommandPlaceholder(cx) },
			Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
		},
		motion.Button{
			TestID:    "studio-ctrl-cmd-send",
			LabelFunc: func() string { return locales.SessionSend(cx) },
			OnPress:   func(core.PressEvent) { d.sendInlineCommand(emp) },
			Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 11), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: ctrlTeal()},
			Children:  []core.Node{theme.Icon(lucide.Send, 14, func() core.Color { return core.RGB(0x0b1a31) })},
		},
	}}
}

// actions are the mission and session controls that apply to the employee, nil when none does.
func (d *controlDesk) actions(cx *core.Scope, emp controlEmployee) core.Node {
	quickBtn := func(id string, icon func() *core.SVG, label string, tint core.Color, onPress func()) core.Node {
		return motion.Button{
			TestID:    id,
			LabelFunc: func() string { return label },
			OnPress:   func(core.PressEvent) { onPress() },
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(28), Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: ui.Alpha(tint, .16)},
			Children:  []core.Node{theme.Icon(icon, 13, func() core.Color { return tint }), theme.Text(label, 11.5, ui.Semibold, func() core.Color { return tint })},
		}
	}
	var quickActions []core.Node
	if emp.HasMission && emp.MissionPhase == "review" && emp.MissionStatus == protocol.BotItemNeedsYou {
		quickActions = append(quickActions, quickBtn("studio-ctrl-accept", lucide.CheckCheck, locales.StudioControlApprovePlan(cx), core.RGB(0x4ee89d), func() {
			if it := d.deps.find(emp.MissionID); it.ID != "" {
				d.deps.game.Accept(it)
				d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
			}
		}))
	}
	if emp.Status == ctrlWorking || emp.Status == ctrlThinking {
		quickActions = append(quickActions, quickBtn("studio-ctrl-stop", lucide.Square, locales.SessionStop(cx), core.RGB(0xff8e85), func() {
			if emp.SessionID != "" {
				d.deps.app.Bots.StopSession(emp.SessionID)
			} else if emp.HasMission {
				if it := d.deps.find(emp.MissionID); it.ID != "" {
					d.deps.game.Control(it, "stop", "")
				}
			}
		}))
	}
	if emp.HasMission && (emp.MissionPhase == "stopped" || emp.MissionPhase == "queue-error" || emp.Status == ctrlError) {
		quickActions = append(quickActions, quickBtn("studio-ctrl-resume", lucide.Play, locales.BotsResume(cx), core.RGB(0x77e6cc), func() {
			if it := d.deps.find(emp.MissionID); it.ID != "" {
				d.deps.game.Control(it, "resume", "")
				d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "command")
			}
		}))
	}
	if emp.HasMission && emp.MissionCheck != "" {
		quickActions = append(quickActions, quickBtn("studio-ctrl-recheck", lucide.RefreshCw, locales.StudioControlRecheck(cx), core.RGB(0xffda88), func() {
			if it := d.deps.find(emp.MissionID); it.ID != "" {
				d.deps.game.Control(it, "recheck", emp.MissionCheck)
				d.deps.emitBeam("@ceo", emp.Room, emp.Seat, "command")
			}
		}))
	}
	if emp.SessionID != "" {
		quickActions = append(quickActions, quickBtn("studio-ctrl-open-chat", lucide.MessageCircle, locales.StudioControlOpenChat(cx), core.RGB(0x9fb6d2), func() {
			d.deps.app.OpenSession(emp.SessionID)
		}))
	}
	if len(quickActions) == 0 {
		return nil
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: quickActions}
}

// reassign moves a permanent employee to another room or floor, nil for anyone else.
func (d *controlDesk) reassign(cx *core.Scope, emp controlEmployee) core.Node {
	if emp.StaffRecord == nil {
		return nil
	}
	targetLvl := d.moveLevel.Get()
	if targetLvl < 0 || targetLvl >= d.deps.floors() {
		targetLvl = emp.Level
	}
	targetRm := d.moveRoom.Get()
	if targetRm == "" {
		targetRm = emp.Room
	}
	roomMenuOpen := core.NewSignal(cx, false)
	var roomMenuItems []core.Node
	for _, r := range rooms {
		if !r.assignable() {
			continue
		}
		rm := r
		roomMenuItems = append(roomMenuItems, motion.MenuItem{
			TestID:   "studio-ctrl-move-room-" + rm.id,
			Icon:     studio.StationIcon(d.deps.kind(), rm.id, targetLvl),
			TextFunc: func() string { return d.deps.roomName(rm.id, targetLvl) },
			OnSelect: func() { d.moveRoom.Set(rm.id) },
		})
	}
	var lvlBtns []core.Node
	for l := range d.deps.floors() {
		lv := l
		active := lv == targetLvl
		bg := core.RGBA(0xffffff, .07)
		fg := ctrlMuted
		if active {
			bg = core.RGBA(0xb995ff, .28)
			fg = func() core.Color { return core.RGB(0xd9c2ff) }
		}
		lvlBtns = append(lvlBtns, motion.Button{
			TestID:    fmt.Sprintf("studio-ctrl-move-floor-%d", lv+1),
			LabelFunc: func() string { return fmt.Sprintf("%dF", lv+1) },
			OnPress:   func(core.PressEvent) { d.moveLevel.Set(lv) },
			Style:     core.Style{Height: core.Pt(24), Padding: core.Symmetric(0, 7), CornerRadius: 7, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: bg},
			Children:  []core.Node{theme.Text(fmt.Sprintf("%dF", lv+1), 11, ui.Semibold, fg)},
		})
	}
	canMove := targetLvl != emp.Level || targetRm != emp.Room
	return core.View{
		TestID: "studio-ctrl-reassign",
		Style:  core.Style{Gap: 6, Padding: core.Symmetric(8, 10), CornerRadius: 12, Background: core.RGBA(0xffffff, .04), Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: core.RGBA(0xffffff, .08)}},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: append([]core.Node{
				theme.Icon(lucide.ArrowRightLeft, 13, func() core.Color { return core.RGB(0xb995ff) }),
			}, lvlBtns...)},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				motion.Menu{
					TestID:       "studio-ctrl-move-picker",
					Open:         roomMenuOpen.Get,
					OnOpenChange: func(v bool, _ base.Reason) { roomMenuOpen.Set(v) },
					LabelFunc:    func() string { return d.deps.roomName(targetRm, targetLvl) },
					Trigger:      ui.Button{Icon: studio.StationIcon(d.deps.kind(), targetRm, targetLvl), TextFunc: func() string { return d.deps.roomName(targetRm, targetLvl) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
					Children:     roomMenuItems,
				},
				motion.Button{
					TestID:    "studio-ctrl-move-apply",
					LabelFunc: func() string { return locales.StudioControlReassign(cx) },
					Disabled:  func() bool { return !canMove || d.deps.game.Busy.Get() },
					OnPress: func(core.PressEvent) {
						updated, beam, ok := reassignEmployeePayload(emp, targetLvl, targetRm, newBeamID())
						if !ok {
							return
						}
						d.deps.emitBeam(beam.FromRoom, beam.ToRoom, beam.ToSeat, beam.Kind)
						d.deps.game.Employ(updated, func(saved protocol.StudioEmployee) {
							if saved.Level != d.deps.floorIndex.GetUntracked() {
								d.deps.floorIndex.Set(saved.Level)
							}
							d.deps.focusRoom.Set(saved.Room)
							d.deps.focusSeat.Set(saved.Seat)
							d.deps.app.NotifyInfo(locales.StudioControlMoved(cx))
						})
					},
					Style: core.Style{
						Height:         core.Pt(30),
						Padding:        core.Symmetric(0, 12),
						CornerRadius:   9,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Background:     core.RGB(0x7c5ce6),
					},
					Children: []core.Node{theme.Textf(func() string { return locales.StudioControlReassign(cx) }, 11.5, ui.Semibold, ctrlWhite)},
				},
			}},
		},
	}
}

// dispatchTarget picks the department the next order goes to on the current floor, or leaves the choice to the least busy one.
func (d *controlDesk) dispatchTarget(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	floor := d.deps.floorIndex.Get
	label := func() string {
		if id := d.dispatchRoom.Get(); id != "auto" {
			return d.deps.roomName(id, floor())
		}
		return locales.StudioControlAutoRoom(cx)
	}
	items := []core.Node{
		motion.MenuItem{TestID: "studio-ctrl-dispatch-auto", Icon: lucide.Sparkles, TextFunc: func() string { return locales.StudioControlAutoRoom(cx) }, OnSelect: func() { d.dispatchRoom.Set("auto") }},
	}
	for _, r := range rooms {
		if !r.assignable() {
			continue
		}
		items = append(items, motion.MenuItem{
			TestID:   "studio-ctrl-dispatch-" + r.id,
			Icon:     func() *core.SVG { return studio.StationIcon(d.deps.kind(), r.id, floor())() },
			TextFunc: func() string { return d.deps.roomName(r.id, floor()) },
			OnSelect: func() { d.dispatchRoom.Set(r.id) },
		})
	}
	return motion.Menu{
		TestID:       "studio-ctrl-dispatch-target",
		Open:         open.Get,
		OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
		LabelFunc:    label,
		Trigger:      ui.Button{Icon: lucide.Compass, TextFunc: label, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
		Children:     items,
	}
}
