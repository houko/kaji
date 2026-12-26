package orders

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// FormText is a text of the order form, which lives in the draft of the picked project and department.
type FormText struct {
	get func() string
	set func(string)
}

func NewFormText(get func() string, set func(string)) FormText { return FormText{get: get, set: set} }

func SignalText(s *core.Signal[string]) FormText { return FormText{s.Get, s.Set} }

// OrderForm is an order as the phone's Compose page writes it: the office's own drafts, choices and gates.
type OrderForm struct {
	App  *state.AppState
	Game *state.StudioState

	Company    func() protocol.StudioProfile
	Floors     func() int
	Floor      *core.Signal[int]
	Room       func() companydata.StudioRoom
	PickFloor  func(int)
	PickRoom   func(int)
	RoomLead   func(companydata.StudioRoom) string
	Continuing func() bool
	StartOver  func()
	Project    *core.Signal[string]

	// ordering is on while Compose writes an order, and aim points it at a project, a department and who leads.
	Ordering *core.Signal[bool]
	Aim      func(project, room string, level int, lead string)
	// blocked says why the order cannot go although it is written, "" when it can.
	Blocked func() string

	Lead      *core.Signal[string]
	Candidate func() protocol.Bot
	LeadName  func() string
	PickLead  func(string)
	Swarm     func() bool // the lead is AGY's own swarm
	Seats     func() int
	SetSeats  func(int)

	Brief, Criteria, Check, DesignCheck, QualityCheck FormText

	Native, Kickoff                    *core.Signal[bool]
	Members, Parallel, Quotas, Budget  FormText
	SwarmHint                          func() string
	CanCycle                           func() bool
	Cycling, Managed, Recruit, Release *core.Signal[bool]
	CycleHint                          func() string
	Objective, CycleBudget, CycleTurns FormText
	TurnMinutes, CheckMinutes, Heads   FormText
	Signals, Rounds, Repairs, Watch    FormText

	Dispatch                                                            func(delivery, enqueue, cycle bool)
	CannotDispatch, CannotDeliver, CannotQueue, CannotSave, CannotCycle func() bool

	Save       func()
	Plans      func() []companydata.StudioPlan
	PlanPlace  func(companydata.StudioPlan) string
	LoadPlan   func(companydata.StudioPlan)
	DeletePlan func(string)
}

// options are the parts of an order besides its text, its project and who does it: where it lands and who leads, what must hold when it is done, how many work on it, and what else can become of it.
func (f OrderForm) options(cx *core.Scope, w *WorkCompose) core.Node {
	app := f.App
	const none, departments, leads = 0, 1, 2
	sheet := core.NewSignal(cx, none)
	offline := func(gate func() bool) func() bool {
		return func() bool { return !phone.Online(app) || f.Game.Busy.Get() || gate() }
	}
	say := func(text func(*core.Scope) string) func() string { return func() string { return text(cx) } }
	inset := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 14, Padding: core.Symmetric(12, phone.Inset)}, Children: children}
	}
	field := func(id string, label, hint func() string, text FormText) phone.OrderField {
		return phone.OrderField{TestID: id, Label: label, Hint: hint, Value: text.get, OnChange: text.set}
	}
	command := func(id string, label, hint func(*core.Scope) string, text FormText) core.Node {
		in := field(id, say(label), say(hint), text)
		in.Mono = true
		return in
	}
	number := func(id string, label, hint func() string, text FormText) core.Node {
		in := field(id, label, hint, text)
		in.Number = true
		return in
	}
	hasProject := func() bool { return f.Project.Get() != "" }

	native := core.Show{When: f.Native.Get, Then: func(cx *core.Scope) core.Node {
		return inset(
			number("studio-member-count", say(locales.StudioMemberCount), nil, f.Members),
			number("studio-parallel", say(locales.StudioParallel), nil, f.Parallel),
			field("studio-quotas", say(locales.StudioQuotas), nil, f.Quotas),
			number("studio-budget", say(locales.StudioBudgetUSD), f.SwarmHint, f.Budget),
			phone.OrderBleed(phone.OrderSwitch{TestID: "studio-kickoff", Text: say(locales.StudioKickoff), Note: func() string {
				n, _ := strconv.Atoi(strings.TrimSpace(f.Members.get()))
				return fmt.Sprintf("%s · %d + %s", locales.StudioTurns(cx), 2+2*n, locales.StudioExtraTurns(cx))
			}, On: f.Kickoff.Get, OnChange: f.Kickoff.Set}),
		)
	}}
	cycle := core.Show{When: func() bool { return f.CanCycle() && f.Cycling.Get() }, Then: func(cx *core.Scope) core.Node {
		toggle := func(id string, label, note func(*core.Scope) string, on *core.Signal[bool]) core.Node {
			s := phone.OrderSwitch{TestID: id, Text: say(label), On: on.Get, OnChange: on.Set}
			if note != nil {
				s.Note = say(note)
			}
			return phone.OrderBleed(s)
		}
		when := func(on func() bool, build func(*core.Scope) core.Node) core.Node {
			return core.Show{When: on, Then: build}
		}
		return inset(
			phone.OrderBleed(phone.OrderSwitch{TestID: "studio-managed", Text: say(locales.StudioManaged), Note: f.CycleHint, On: f.Managed.Get, OnChange: f.Managed.Set}),
			when(f.Managed.Get, func(*core.Scope) core.Node {
				return field("studio-objective", say(locales.StudioObjective), say(locales.StudioObjectiveHint), f.Objective)
			}),
			number("studio-cycle-budget", say(locales.StudioBudgetUSD), func() string {
				if f.Managed.Get() && f.Candidate().Provider != "demo" {
					return locales.StudioManagedBudget(cx)
				}
				return locales.StudioCycleBudget(cx)
			}, f.CycleBudget),
			number("studio-cycle-turns", say(locales.StudioTurnCeiling), say(locales.StudioTurnCeilingHint), f.CycleTurns),
			number("studio-turn-minutes", say(locales.StudioTurnMinutes), func() string {
				if !f.Managed.Get() {
					return locales.StudioTurnMinutesNoLimit(cx)
				}
				return locales.StudioTurnMinutesHint(cx, strconv.Itoa(f.Company().TurnMinutes))
			}, f.TurnMinutes),
			number("studio-check-minutes", say(locales.StudioCheckMinutes), func() string { return locales.StudioCheckMinutesHint(cx, strconv.Itoa(f.Company().CheckMinutes)) }, f.CheckMinutes),
			when(hasProject, func(*core.Scope) core.Node {
				return command("studio-design-check", locales.StudioDesignCheck, locales.StudioDesignCheckHint, f.DesignCheck)
			}),
			when(hasProject, func(*core.Scope) core.Node {
				return command("studio-signals", locales.StudioSignals, locales.StudioSignalsHint, f.Signals)
			}),
			when(func() bool { return f.Managed.Get() && hasProject() && f.Candidate().Provider != "demo" }, func(*core.Scope) core.Node {
				return command("studio-quality-check", locales.StudioQualityCheck, locales.StudioQualityCheckHint, f.QualityCheck)
			}),
			toggle("studio-recruit-heads", locales.StudioRecruitHeads, nil, f.Recruit),
			when(f.Recruit.Get, func(*core.Scope) core.Node {
				return command("studio-head-models", locales.StudioHeadModels, locales.StudioHeadModelsHint, f.Heads)
			}),
			when(f.Managed.Get, func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 14}, Children: []core.Node{
					toggle("studio-auto-release", locales.StudioAutoRelease, nil, f.Release),
					number("studio-auto-rounds", say(locales.StudioAutoRounds), say(locales.StudioAutoRoundsHint), f.Rounds),
					number("studio-repairs", say(locales.StudioRepairs), func() string {
						return locales.StudioRepairsHint(cx, strconv.Itoa(protocol.MaxStudioRepairs), strconv.Itoa(f.Company().Repairs))
					}, f.Repairs),
					number("studio-watch-hours", say(locales.StudioWatchHours), say(locales.StudioWatchHoursHint), f.Watch),
				}}
			}),
		)
	}}
	alone := func() bool { return !f.Native.Get() && !f.Swarm() }
	cycling := func() bool { return f.CanCycle() && f.Cycling.Get() }
	// What sends the order closes the sheet with it.
	send := func(delivery, enqueue bool) func() {
		return func() {
			w.Options.Set(false)
			w.sent(cx)
			f.Dispatch(delivery, enqueue, false)
		}
	}
	more := phone.Actions(cx,
		core.Show{When: func() bool { return alone() && f.Room().ID == "product" && !cycling() }, Then: func(cx *core.Scope) core.Node {
			return phone.OrderAction{TestID: "studio-deliver", Icon: lucide.Users, Text: say(locales.StudioFullDelivery), Disabled: offline(f.CannotDeliver), OnPress: send(true, false)}
		}},
		core.Show{When: func() bool { return !cycling() }, Then: func(cx *core.Scope) core.Node {
			return phone.OrderAction{TestID: "studio-enqueue", Icon: lucide.ListPlus, Text: say(locales.StudioAddQueue), Disabled: offline(f.CannotQueue), OnPress: send(false, true)}
		}},
		phone.OrderAction{TestID: "studio-save-plan", Icon: lucide.NotebookPen, Text: say(locales.StudioSavePlan), Disabled: f.CannotSave, OnPress: f.Save},
		core.Show{When: f.Continuing, Then: func(cx *core.Scope) core.Node {
			return phone.OrderAction{TestID: "studio-reset", Icon: lucide.FilePlus, Text: say(locales.StudioNew), OnPress: f.StartOver}
		}},
	)
	return core.View{TestID: "studio-order-form", Style: core.Style{Padding: core.Edges{Bottom: 12}}, Children: []core.Node{
		phone.Actions(cx,
			phone.OrderAction{TestID: "studio-department", Icon: func() *core.SVG { return studio.StationIcon(f.Company().Kind, f.Room().ID, f.Floor.Get())() }, Text: say(locales.PhWorkDepartment), Value: func() string { return w.Desk.Place(f.Room().ID, f.Floor.Get()) }, Push: true, OnPress: func() { sheet.Set(departments) }},
			phone.OrderAction{TestID: "studio-lead", Icon: lucide.UserRound, Text: say(locales.StudioTeamLeader), Value: func() string {
				if f.Swarm() {
					return locales.StudioSwarm(cx)
				}
				return f.Candidate().Name + " · " + f.Candidate().Provider
			}, Push: true, OnPress: func() { sheet.Set(leads) }},
			core.Show{When: func() bool { return f.Lead.Get() == "new" }, Then: func(cx *core.Scope) core.Node {
				return companydata.HomeConfigPicker(cx, app, func(_ func() *core.SVG, session, model func() string) core.Node {
					return phone.MenuRow{TestID: "studio-lead-model", Icon: lucide.Cpu, Text: say(locales.PhWorkModel), Value: func() string { return session() + " · " + model() }}
				})
			}},
		),
		phone.OrderRule(cx),
		inset(
			core.Show{When: alone, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
					phone.Label(say(locales.StudioSeats), phone.TypeMeta, phone.ColorsOf(cx).Muted, 1),
					core.Dynamic(func(cx *core.Scope) core.Node {
						var limits []int
						for n := 1; n <= f.Company().Hires; n++ {
							limits = append(limits, n)
						}
						return phone.Segments(cx, "studio-limit-", limits, strconv.Itoa, strconv.Itoa, f.Seats, f.SetSeats)
					}),
				}}
			}},
			phone.OrderField{TestID: "studio-criteria", Label: say(locales.StudioCriteria), Value: f.Criteria.get, OnChange: f.Criteria.set, Multiline: true},
		),
		core.Show{When: func() bool { return !f.Swarm() }, Then: func(cx *core.Scope) core.Node {
			return core.Group{phone.OrderRule(cx), phone.OrderSwitch{TestID: "studio-native", Icon: lucide.Network, Text: say(locales.StudioNative), On: f.Native.Get, OnChange: f.Native.Set}, native}
		}},
		core.Show{When: f.CanCycle, Then: func(cx *core.Scope) core.Node {
			return core.Group{phone.OrderRule(cx), phone.OrderSwitch{TestID: "studio-cycle", Icon: lucide.GitBranch, Text: say(locales.StudioCycle), On: f.Cycling.Get, OnChange: func(on bool) {
				f.Objective.set("")
				f.Managed.Set(false)
				f.Cycling.Set(on)
			}}, cycle}
		}},
		phone.OrderRule(cx), more,
		core.Show{When: func() bool { return len(f.Plans()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "studio-plans", Children: []core.Node{
				phone.SectionHeader(cx, say(locales.StudioPlans), func() string { return strconv.Itoa(len(f.Plans())) }),
				core.View{Children: []core.Node{core.Each(f.Plans, func(p companydata.StudioPlan) string { return p.ID }, f.plan(w))}},
			}}
		}},
		f.sheets(cx, w, sheet, departments, leads),
	}}
}

// plan is an order saved for later: a press brings it back into the form, and deleting it takes a second press.
func (f OrderForm) plan(w *WorkCompose) func(*core.Scope, func() companydata.StudioPlan, func() int) core.Node {
	return func(cx *core.Scope, item func() companydata.StudioPlan, _ func() int) core.Node {
		id, confirm := item().ID, core.NewSignal(cx, false)
		return core.Group{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
				phone.OrderRow{TestID: "studio-load-plan-" + id, Avatar: phone.Avatar{Name: func() string { return item().Brief }, Logo: lucide.NotebookPen, Size: phone.AvatarRow}, Title: func() string { return item().Brief }, Detail: func() string { return f.PlanPlace(item()) }, OnPress: func() { w.Unfill(); f.LoadPlan(item()); w.planned() }},
			}},
			core.Show{When: confirm.Get, Then: func(cx *core.Scope) core.Node {
				return phone.TextAction(cx, "studio-delete-"+id, func() string { return locales.StudioConfirmDelete(cx) }, func() { f.DeletePlan(id) })
			}, Else: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "studio-delete-" + id, Icon: lucide.Trash, Size: 20, Label: func() string { return locales.ActionDelete(cx) + ", " + item().Brief }, OnPress: func() { confirm.Set(true) }}
			}},
			core.View{Style: core.Style{Width: core.Pt(6)}},
		}}, phone.Hairline(cx, phone.TextEdge)}
	}
}

// sheets are the options' lists: a department on one of the company's floors, and a lead.
func (f OrderForm) sheets(cx *core.Scope, w *WorkCompose, sheet *core.Signal[int], departments, leads int) core.Node {
	shut := func() { sheet.Set(0) }
	of := func(kind int, title func(*core.Scope) string, children ...core.Node) core.Node {
		return phone.Sheet{TestID: fmt.Sprintf("studio-sheet-%d", kind), Open: func() bool { return sheet.Get() == kind }, OnClose: shut, Title: func() string { return title(cx) }, Children: children}
	}
	choice := func(id string, icon phone.Icon, text, value func() string, on func() bool, pick func()) core.Node {
		return phone.OrderAction{TestID: id, Icon: icon, Text: text, Value: value, Checked: on, OnPress: func() { shut(); pick() }}
	}
	var rows []core.Node
	for i, r := range companydata.Rooms {
		if r.Assignable() {
			named := func() companydata.StudioRoom { return companydata.StudioFloorRoom(f.Company().Kind, r, f.Floor.Get()) }
			rows = append(rows, choice("studio-room-"+r.ID, func() *core.SVG { return studio.StationIcon(f.Company().Kind, r.ID, f.Floor.Get())() }, func() string { return named().Title(cx) }, func() string { return f.RoomLead(named()) }, func() bool { return f.Room().ID == r.ID }, func() { f.PickRoom(i); w.moved() }))
		}
	}
	return core.Group{
		of(departments, locales.PhoneDepartments,
			core.Show{When: func() bool { return f.Floors() > 1 }, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node {
					levels := make([]int, f.Floors())
					for i := range levels {
						levels[i] = i
					}
					name := func(level int) string { return fmt.Sprintf("%dF", level+1) }
					return core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 8}}, Children: []core.Node{phone.Segments(cx, "studio-floor-", levels, name, name, f.Floor.Get, func(level int) { f.PickFloor(level); w.moved() })}}
				})
			}},
			phone.Actions(cx, rows...)),
		of(leads, locales.StudioTeamLeader, phone.Actions(cx,
			choice("studio-demo", lucide.UserRound, f.LeadName, func() string { return locales.StudioDemo(cx) }, func() bool { return f.Lead.Get() == "demo" }, func() { f.PickLead("demo") }),
			choice("studio-new-lead", lucide.Plus, func() string { return locales.StudioHire(cx) }, func() string { return f.App.Home.Config.Get().Provider }, func() bool { return f.Lead.Get() == "new" }, func() { f.PickLead("new") }),
			choice("studio-swarm", lucide.Users, func() string { return locales.StudioSwarm(cx) }, nil, f.Swarm, func() { f.PickLead(companydata.StudioSwarmLead) }),
			core.Each(f.App.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
				id := b().ID
				return phone.ActionRow{TestID: "studio-bot-" + id, Leading: BotAvatar(f.App, b, phone.AvatarQueue, nil), Text: func() string { return b().Name }, Value: func() string { return b().Provider }, Checked: func() bool { return f.Lead.Get() == id }, Disabled: func() bool { return b().Paused }, OnPress: func() { shut(); f.PickLead(id) }}
			}),
		)),
	}
}
