package company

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

func CtrlGold() core.Color  { return core.RGB(0xffda88) }
func CtrlTeal() core.Color  { return core.RGB(0x77e6cc) }
func CtrlWhite() core.Color { return core.RGB(0xffffff) }
func CtrlMuted() core.Color { return core.RGB(0x9fb6d2) }

// ControlDesk is the Central Control Room without its layout: the roster, the orders it sends and the parts of an employee's card. The desktop draws it over the 3D office (studioControlRoomOverlay) and the phone as a page (studioControlRoomPhone).
type ControlDesk struct {
	Deps ControlRoomDeps

	StatusFilter  *core.Signal[string]
	AllFloors     *core.Signal[bool]
	commandText   *core.Signal[string]
	replyText     *core.Signal[string]
	BottomTab     *core.Signal[string] // "dispatch" | "broadcast"
	dispatchRoom  *core.Signal[string]
	DispatchText  *core.Signal[string]
	BroadcastText *core.Signal[string]
	MoveLevel     *core.Signal[int]
	MoveRoom      *core.Signal[string]

	Roster             func() []ControlEmployee
	SelectEmployee     func(ControlEmployee)
	ClearSelection     func()
	sendInlineCommand  func(ControlEmployee)
	SendGlobalDispatch func()
	SendBroadcast      func(summonMeeting bool)
	// broadcastEnded learns whether the host took a broadcast's text, once for each of those it went to. It may be nil.
	BroadcastEnded func(text string, taken bool)
	// dispatch gives order to its room in the chosen project, and runs sent once the host has it.
	Dispatch func(order protocol.StudioOrder, beamKind string, sent func())
}

func NewControlDesk(cx *core.Scope, deps ControlRoomDeps) *ControlDesk {
	d := &ControlDesk{
		Deps:          deps,
		StatusFilter:  core.NewSignal(cx, "all"),
		AllFloors:     core.NewSignal(cx, true),
		commandText:   core.NewSignal(cx, ""),
		replyText:     core.NewSignal(cx, ""),
		BottomTab:     core.NewSignal(cx, "dispatch"),
		dispatchRoom:  core.NewSignal(cx, "auto"),
		DispatchText:  core.NewSignal(cx, ""),
		BroadcastText: core.NewSignal(cx, ""),
		MoveLevel:     core.NewSignal(cx, -1),
		MoveRoom:      core.NewSignal(cx, ""),
	}

	d.Roster = core.NewMemoFunc(cx, func() []ControlEmployee {
		return BuildControlRoster(
			deps.Game.Staff.Get(),
			deps.Items(),
			deps.Bots(),
			deps.App.Sessions.Get(),
			deps.House.Get(),
			deps.Floors(),
			time.Now(),
		)
	}, func(a, b []ControlEmployee) bool { return false }).Get

	d.SelectEmployee = func(e ControlEmployee) {
		if e.Level >= 0 && e.Level < deps.Floors() && e.Level != deps.FloorIndex.GetUntracked() {
			deps.FloorIndex.Set(e.Level)
		}
		deps.SelectedID.Set(e.ID)
		deps.FocusRoom.Set(e.Room)
		deps.FocusSeat.Set(e.Seat)
		d.MoveLevel.Set(e.Level)
		d.MoveRoom.Set(e.Room)
		d.replyText.Set("")
	}

	d.ClearSelection = func() {
		deps.SelectedID.Set("")
		deps.FocusRoom.Set("")
		deps.FocusSeat.Set(-1)
	}

	d.Dispatch = func(order protocol.StudioOrder, beamKind string, sent func()) {
		order.Brief = strings.TrimSpace(order.Brief)
		if order.Brief == "" {
			return
		}
		order.ProjectID, order.Upper, order.Seats = deps.ProjectID(), order.Level > 0, deps.SeatCount()
		starter := deps.DefaultStarter(order.Room, order.Level)
		deps.EmitBeam("@ceo", order.Room, -1, beamKind)
		deps.Game.Dispatch(order, starter, func(protocol.BotItem) {
			if sent != nil {
				sent()
			}
			deps.App.NotifyInfo(locales.StudioControlSent(cx))
		})
	}

	d.sendInlineCommand = func(emp ControlEmployee) {
		text := strings.TrimSpace(d.commandText.GetUntracked())
		if text == "" {
			return
		}
		plan := PlanControlCommand(emp, text)
		d.commandText.Set("")
		deps.EmitBeam("@ceo", plan.Room, emp.Seat, plan.BeamKind)
		switch plan.Route {
		case RouteSteer, RouteSession:
			deps.Game.CommandSession(plan.SessionID, plan.Text, plan.Route == RouteSteer, func(ok bool) {
				if ok {
					deps.App.NotifyInfo(locales.StudioControlSent(cx))
				} else if deps.SelectedID.GetUntracked() == emp.ID && d.commandText.GetUntracked() == "" {
					// What the host did not take goes back into the field.
					d.commandText.Set(text)
				}
			})
		case RouteMissionNote:
			if it := deps.Find(plan.MissionID); it.ID != "" {
				deps.Game.ControlMission(it, protocol.StudioControl{Action: "note", Assignment: plan.Text})
				deps.App.NotifyInfo(locales.StudioControlSent(cx))
			}
		default:
			d.Dispatch(protocol.StudioOrder{BotID: plan.BotID, Room: plan.Room, Level: plan.Level, Brief: plan.Text}, "dispatch", nil)
		}
	}

	d.SendGlobalDispatch = func() {
		brief := strings.TrimSpace(d.DispatchText.GetUntracked())
		if brief == "" {
			return
		}
		level := deps.FloorIndex.GetUntracked()
		target := d.dispatchRoom.GetUntracked()
		if target == "" || target == "auto" {
			target = PickAutoDispatchRoom(d.Roster(), level, deps.ProjectID() != "")
		}
		// The brief stays in the field until the host takes the order, so a dropped connection never loses it.
		d.Dispatch(protocol.StudioOrder{Room: target, Level: level, Brief: brief}, "dispatch", func() {
			if strings.TrimSpace(d.DispatchText.GetUntracked()) == brief {
				d.DispatchText.Set("")
			}
		})
	}

	d.SendBroadcast = func(summonMeeting bool) {
		text := strings.TrimSpace(d.BroadcastText.GetUntracked())
		if text == "" && !summonMeeting {
			return
		}
		if text == "" && summonMeeting {
			text = locales.StudioControlSummon(cx)
		}
		d.BroadcastText.Set("")
		level := deps.FloorIndex.GetUntracked()
		if summonMeeting {
			// Emit converging beams from active rooms into the meeting room.
			seenRooms := map[string]bool{}
			for _, e := range d.Roster() {
				if e.Level == level && e.Room != "" && e.Room != "meeting" && !seenRooms[e.Room] {
					seenRooms[e.Room] = true
					deps.EmitBeam(e.Room, "meeting", -1, "broadcast")
				}
			}
			deps.EmitBeam("@ceo", "meeting", -1, "broadcast")
			d.Dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: text}, "broadcast", nil)
			return
		}
		var ended func(bool)
		if d.BroadcastEnded != nil {
			ended = func(taken bool) { d.BroadcastEnded(text, taken) }
		}
		sent := 0
		seenMission := map[string]bool{}
		seenSession := map[string]bool{}
		for _, e := range d.Roster() {
			if e.Status == CtrlIdle && !e.HasMission {
				continue
			}
			if e.SessionID != "" && !seenSession[e.SessionID] {
				seenSession[e.SessionID] = true
				deps.Game.CommandSession(e.SessionID, text, e.Status == CtrlWorking || e.Status == CtrlThinking, ended)
				if e.Level == level {
					deps.EmitBeam("@ceo", e.Room, e.Seat, "broadcast")
				}
				sent++
			} else if e.HasMission && e.MissionID != "" && e.MissionStatus != protocol.BotItemClosed && !seenMission[e.MissionID] {
				seenMission[e.MissionID] = true
				if it := deps.Find(e.MissionID); it.ID != "" {
					deps.Game.ControlMission(it, protocol.StudioControl{Action: "note", Assignment: text})
					if e.Level == level {
						deps.EmitBeam("@ceo", e.Room, -1, "broadcast")
					}
					sent++
				}
			}
		}
		for _, g := range deps.App.Bots.Groups.GetUntracked() {
			if g.ID != "" {
				deps.Game.BroadcastGroup(g.ID, text, ended)
				sent++
			}
		}
		if sent == 0 {
			// No active room yet — dispatch to the meeting room as an all-hands kickoff.
			deps.EmitBeam("@ceo", "meeting", -1, "broadcast")
			var taken func()
			if ended != nil {
				ended(false)
				taken = func() { ended(true) }
			}
			d.Dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: text}, "broadcast", taken)
			return
		}
		deps.App.NotifyInfo(locales.StudioControlBroadcastSent(cx))
	}
	return d
}

// permission answers the employee's first pending permission in place, nil when none waits.
func (d *ControlDesk) Permission(cx *core.Scope, emp ControlEmployee) core.Node {
	if len(emp.Permissions) == 0 {
		return nil
	}
	perm := emp.Permissions[0]
	permTitle := NonEmptyStr(perm.Title, perm.ToolName)
	permDetail := NonEmptyStr(perm.Command, perm.FilePath, perm.Description)
	permKids := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			theme.Icon(lucide.ShieldCheck, 15, func() core.Color { return core.RGB(0xffb648) }),
			core.Text{Content: permTitle, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(CtrlWhite)},
		}},
	}
	if permDetail != "" {
		permKids = append(permKids, core.Text{Content: permDetail, MaxLines: 2, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(CtrlMuted)})
	}
	permKids = append(permKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
		motion.Button{
			TestID:    "studio-ctrl-perm-allow",
			LabelFunc: func() string { return locales.PermissionAllowOnce(cx) },
			OnPress: func(core.PressEvent) {
				d.Deps.App.ResolvePermission(emp.SessionID, perm.ID, protocol.PermissionAllowOnce)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
			},
			Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
			Children: []core.Node{theme.Icon(lucide.Check, 13, CtrlWhite), theme.Textf(func() string { return locales.PermissionAllowOnce(cx) }, 11.5, ui.Semibold, CtrlWhite)},
		},
		motion.Button{
			TestID:    "studio-ctrl-perm-always",
			LabelFunc: func() string { return locales.PermissionAllowAlways(cx) },
			OnPress: func(core.PressEvent) {
				d.Deps.App.ResolvePermission(emp.SessionID, perm.ID, protocol.PermissionAllowAlways)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
			},
			Style:    core.Style{Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: core.RGBA(0x46f0c8, .18)},
			Children: []core.Node{theme.Textf(func() string { return locales.PermissionAllowAlways(cx) }, 11.5, ui.Semibold, CtrlTeal)},
		},
		motion.Button{
			TestID:    "studio-ctrl-perm-deny",
			LabelFunc: func() string { return locales.PermissionDeny(cx) },
			OnPress: func(core.PressEvent) {
				d.Deps.App.DenyPermission(emp.SessionID, perm.ID, "")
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
func (d *ControlDesk) Question(cx *core.Scope, emp ControlEmployee) core.Node {
	if len(emp.Questions) == 0 {
		return nil
	}
	q := emp.Questions[0]
	qHeader := NonEmptyStr(q.Title, locales.StudioApprovals(cx))
	qBody := q.PlanText
	qKey := qHeader
	var opts []protocol.SessionQuestionOption
	if len(q.Questions) > 0 {
		qBody = q.Questions[0].Question
		qKey = NonEmptyStr(q.Questions[0].Header, q.Questions[0].Question)
		opts = q.Questions[0].Options
	}
	qKids := []core.Node{
		core.Text{Content: qHeader, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(CtrlGold)},
	}
	if qBody != "" {
		qKids = append(qKids, core.Text{Content: qBody, MaxLines: 3, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(CtrlWhite)})
	}
	if q.Kind == "plan" {
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
			motion.Button{
				TestID:    "studio-ctrl-plan-approve",
				LabelFunc: func() string { return locales.StudioControlApprovePlan(cx) },
				OnPress: func(core.PressEvent) {
					d.Deps.App.AnswerQuestion(protocol.QuestionAnswerRequest{SessionID: emp.SessionID, QuestionID: q.ID, Approved: true})
					d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
				},
				Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 5, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
				Children: []core.Node{theme.Icon(lucide.CheckCheck, 14, CtrlWhite), theme.Textf(func() string { return locales.StudioControlApprovePlan(cx) }, 12, ui.Semibold, CtrlWhite)},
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
					d.Deps.App.AnswerQuestion(protocol.QuestionAnswerRequest{
						SessionID:  emp.SessionID,
						QuestionID: q.ID,
						Approved:   true,
						Answers:    map[string]string{qKey: opt.Label},
					})
					d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
				},
				Style:    core.Style{Padding: core.Symmetric(5, 10), MinHeight: core.Pt(26), JustifyContent: core.JustifyCenter, CornerRadius: 9, Background: core.RGBA(0x77e6cc, .18)},
				Children: []core.Node{theme.Text(opt.Label, 11.5, ui.Semibold, CtrlTeal)},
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
			d.Deps.App.AnswerQuestion(protocol.QuestionAnswerRequest{
				SessionID:  emp.SessionID,
				QuestionID: q.ID,
				Approved:   true,
				Answers:    map[string]string{qKey: ans},
				Feedback:   ans,
			})
			d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
		}
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			motion.Input{TestID: "studio-ctrl-reply-input", Value: d.replyText.Get, OnChange: d.replyText.Set, OnSubmit: func(string) { submitReply() }, PlaceholderFunc: func() string { return locales.StudioControlReplyPlaceholder(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}},
			motion.Button{TestID: "studio-ctrl-reply-send", LabelFunc: func() string { return locales.StudioControlReply(cx) }, OnPress: func(core.PressEvent) { submitReply() }, Style: core.Style{Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 9, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: CtrlGold()}, Children: []core.Node{theme.Textf(func() string { return locales.StudioControlReply(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })}},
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
func (d *ControlDesk) Command(cx *core.Scope, emp ControlEmployee) core.Node {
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
			Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 11), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: CtrlTeal()},
			Children:  []core.Node{theme.Icon(lucide.Send, 14, func() core.Color { return core.RGB(0x0b1a31) })},
		},
	}}
}

// actions are the mission and session controls that apply to the employee, nil when none does.
func (d *ControlDesk) Actions(cx *core.Scope, emp ControlEmployee) core.Node {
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
			if it := d.Deps.Find(emp.MissionID); it.ID != "" {
				d.Deps.Game.Accept(it)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
			}
		}))
	}
	if emp.Status == CtrlWorking || emp.Status == CtrlThinking {
		quickActions = append(quickActions, quickBtn("studio-ctrl-stop", lucide.Square, locales.SessionStop(cx), core.RGB(0xff8e85), func() {
			if emp.SessionID != "" {
				d.Deps.App.Bots.StopSession(emp.SessionID)
			} else if emp.HasMission {
				if it := d.Deps.Find(emp.MissionID); it.ID != "" {
					d.Deps.Game.Control(it, "stop", "")
				}
			}
		}))
	}
	if emp.HasMission && (emp.MissionPhase == "stopped" || emp.MissionPhase == "queue-error" || emp.Status == CtrlError) {
		quickActions = append(quickActions, quickBtn("studio-ctrl-resume", lucide.Play, locales.BotsResume(cx), core.RGB(0x77e6cc), func() {
			if it := d.Deps.Find(emp.MissionID); it.ID != "" {
				d.Deps.Game.Control(it, "resume", "")
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "command")
			}
		}))
	}
	if emp.HasMission && emp.MissionCheck != "" {
		quickActions = append(quickActions, quickBtn("studio-ctrl-recheck", lucide.RefreshCw, locales.StudioControlRecheck(cx), core.RGB(0xffda88), func() {
			if it := d.Deps.Find(emp.MissionID); it.ID != "" {
				d.Deps.Game.Control(it, "recheck", emp.MissionCheck)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "command")
			}
		}))
	}
	if emp.SessionID != "" {
		quickActions = append(quickActions, quickBtn("studio-ctrl-open-chat", lucide.MessageCircle, locales.StudioControlOpenChat(cx), core.RGB(0x9fb6d2), func() {
			d.Deps.App.OpenSession(emp.SessionID)
		}))
	}
	if len(quickActions) == 0 {
		return nil
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: quickActions}
}

// reassign moves a permanent employee to another room or floor, nil for anyone else.
func (d *ControlDesk) Reassign(cx *core.Scope, emp ControlEmployee) core.Node {
	if emp.StaffRecord == nil {
		return nil
	}
	targetLvl := d.MoveLevel.Get()
	if targetLvl < 0 || targetLvl >= d.Deps.Floors() {
		targetLvl = emp.Level
	}
	targetRm := d.MoveRoom.Get()
	if targetRm == "" {
		targetRm = emp.Room
	}
	roomMenuOpen := core.NewSignal(cx, false)
	var roomMenuItems []core.Node
	for _, r := range Rooms {
		if !r.Assignable() {
			continue
		}
		rm := r
		roomMenuItems = append(roomMenuItems, motion.MenuItem{
			TestID:   "studio-ctrl-move-room-" + rm.ID,
			Icon:     studio.StationIcon(d.Deps.Kind(), rm.ID, targetLvl),
			TextFunc: func() string { return d.Deps.RoomName(rm.ID, targetLvl) },
			OnSelect: func() { d.MoveRoom.Set(rm.ID) },
		})
	}
	var lvlBtns []core.Node
	for l := range d.Deps.Floors() {
		lv := l
		active := lv == targetLvl
		bg := core.RGBA(0xffffff, .07)
		fg := CtrlMuted
		if active {
			bg = core.RGBA(0xb995ff, .28)
			fg = func() core.Color { return core.RGB(0xd9c2ff) }
		}
		lvlBtns = append(lvlBtns, motion.Button{
			TestID:    fmt.Sprintf("studio-ctrl-move-floor-%d", lv+1),
			LabelFunc: func() string { return fmt.Sprintf("%dF", lv+1) },
			OnPress:   func(core.PressEvent) { d.MoveLevel.Set(lv) },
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
					LabelFunc:    func() string { return d.Deps.RoomName(targetRm, targetLvl) },
					Trigger:      ui.Button{Icon: studio.StationIcon(d.Deps.Kind(), targetRm, targetLvl), TextFunc: func() string { return d.Deps.RoomName(targetRm, targetLvl) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
					Children:     roomMenuItems,
				},
				motion.Button{
					TestID:    "studio-ctrl-move-apply",
					LabelFunc: func() string { return locales.StudioControlReassign(cx) },
					Disabled:  func() bool { return !canMove || d.Deps.Game.Busy.Get() },
					OnPress: func(core.PressEvent) {
						updated, beam, ok := ReassignEmployeePayload(emp, targetLvl, targetRm, NewBeamID())
						if !ok {
							return
						}
						d.Deps.EmitBeam(beam.FromRoom, beam.ToRoom, beam.ToSeat, beam.Kind)
						d.Deps.Game.Employ(updated, func(saved protocol.StudioEmployee) {
							if saved.Level != d.Deps.FloorIndex.GetUntracked() {
								d.Deps.FloorIndex.Set(saved.Level)
							}
							d.Deps.FocusRoom.Set(saved.Room)
							d.Deps.FocusSeat.Set(saved.Seat)
							d.Deps.App.NotifyInfo(locales.StudioControlMoved(cx))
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
					Children: []core.Node{theme.Textf(func() string { return locales.StudioControlReassign(cx) }, 11.5, ui.Semibold, CtrlWhite)},
				},
			}},
		},
	}
}

// dispatchTarget picks the department the next order goes to on the current floor, or leaves the choice to the least busy one.
func (d *ControlDesk) DispatchTarget(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	floor := d.Deps.FloorIndex.Get
	label := func() string {
		if id := d.dispatchRoom.Get(); id != "auto" {
			return d.Deps.RoomName(id, floor())
		}
		return locales.StudioControlAutoRoom(cx)
	}
	items := []core.Node{
		motion.MenuItem{TestID: "studio-ctrl-dispatch-auto", Icon: lucide.Sparkles, TextFunc: func() string { return locales.StudioControlAutoRoom(cx) }, OnSelect: func() { d.dispatchRoom.Set("auto") }},
	}
	for _, r := range Rooms {
		if !r.Assignable() {
			continue
		}
		items = append(items, motion.MenuItem{
			TestID:   "studio-ctrl-dispatch-" + r.ID,
			Icon:     func() *core.SVG { return studio.StationIcon(d.Deps.Kind(), r.ID, floor())() },
			TextFunc: func() string { return d.Deps.RoomName(r.ID, floor()) },
			OnSelect: func() { d.dispatchRoom.Set(r.ID) },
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
