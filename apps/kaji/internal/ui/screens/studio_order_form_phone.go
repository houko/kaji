package screens

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// formText is a text of the order form, which lives in the draft of the picked project and department.
type formText struct {
	get func() string
	set func(string)
}

func signalText(s *core.Signal[string]) formText { return formText{s.Get, s.Set} }

// orderForm is the full order form of the phone's orders: the office's own drafts, choices and gates, in one column.
type orderForm struct {
	app  *state.AppState
	game *state.StudioState

	company     func() protocol.StudioProfile
	floors      func() int
	floor       *core.Signal[int]
	room        func() studioRoom
	pickFloor   func(int)
	pickRoom    func(int)
	roomLead    func(studioRoom) string
	continuing  func() bool
	startOver   func()
	project     *core.Signal[string]
	projectName func() string
	pickProject func(string)
	linking     *core.Signal[bool]
	path        *core.Signal[string]
	link        func()

	lead      *core.Signal[string]
	candidate func() protocol.Bot
	leadName  func() string
	pickLead  func(string)
	swarm     func() bool // the lead is AGY's own swarm
	seats     func() int
	setSeats  func(int)

	brief, criteria, check, designCheck, qualityCheck formText
	hint                                              func() string

	native, kickoff                    *core.Signal[bool]
	members, parallel, quotas, budget  formText
	swarmHint                          func() string
	canCycle                           func() bool
	cycling, managed, recruit, release *core.Signal[bool]
	cycleHint                          func() string
	objective, cycleBudget, cycleTurns formText
	turnMinutes, checkMinutes, heads   formText
	signals, rounds, repairs, watch    formText

	dispatch                                                            func(delivery, enqueue, cycle bool)
	cannotDispatch, cannotDeliver, cannotQueue, cannotSave, cannotCycle func() bool

	save       func()
	plans      func() []studioPlan
	planPlace  func(studioPlan) string
	loadPlan   func(studioPlan)
	deletePlan func(string)
}

func (f orderForm) page(cx *core.Scope, back func()) core.Node {
	app, game, colors := f.app, f.game, phone.ColorsOf(cx)
	const none, departments, projects, leads = 0, 1, 2, 3
	sheet, top := core.NewSignal(cx, none), &core.Ref{}
	offline := func(gate func() bool) func() bool { return func() bool { return !phone.Online(app) || gate() } }
	say := func(text func(*core.Scope) string) func() string { return func() string { return text(cx) } }
	icon := func(r studioRoom) phone.Icon {
		return func() *core.SVG { return studio.StationIcon(f.company().Kind, r.id, f.floor.Get())() }
	}
	inset := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 14, Padding: core.Symmetric(12, phone.Inset)}, Children: children}
	}
	field := func(id string, label, hint func() string, text formText) phone.OrderField {
		return phone.OrderField{TestID: id, Label: label, Hint: hint, Value: text.get, OnChange: text.set}
	}
	command := func(id string, label, hint func(*core.Scope) string, text formText) core.Node {
		in := field(id, say(label), say(hint), text)
		in.Mono = true
		return in
	}
	number := func(id string, label, hint func() string, text formText) core.Node {
		in := field(id, label, hint, text)
		in.Number = true
		return in
	}
	hasProject := func() bool { return f.project.Get() != "" }

	to := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{
		phone.Label(say(locales.PhoneTo), phone.TypeBody, colors.Faint, 1),
		phone.Picker(cx, "studio-department", func() *core.SVG { return icon(f.room())() }, func() string { return f.room().title(cx) }, core.Style{FontSize: 16, LineHeight: 22, FontWeight: ui.Semibold}, func() { sheet.Set(departments) }),
	}}
	brief := ui.Input{TestID: "studio-brief", Multiline: true, Value: f.brief.get, OnChange: f.brief.set, LabelFunc: say(locales.StudioBrief), PlaceholderFunc: say(locales.StudioBrief),
		Style: phone.TypeCompose.Merge(core.Style{MinHeight: core.Pt(4*24 + 12), Padding: core.Symmetric(6, phone.Inset)}),
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Background(), BorderColor: core.Transparent, CaretColor: colors.AccentText(), Hover: &core.Style{BorderColor: core.Transparent}}
		}}
	native := core.Show{When: f.native.Get, Then: func(cx *core.Scope) core.Node {
		return inset(
			number("studio-member-count", say(locales.StudioMemberCount), nil, f.members),
			number("studio-parallel", say(locales.StudioParallel), nil, f.parallel),
			field("studio-quotas", say(locales.StudioQuotas), nil, f.quotas),
			number("studio-budget", say(locales.StudioBudgetUSD), f.swarmHint, f.budget),
			phone.OrderBleed(phone.OrderSwitch{TestID: "studio-kickoff", Text: say(locales.StudioKickoff), Note: func() string {
				n, _ := strconv.Atoi(strings.TrimSpace(f.members.get()))
				return fmt.Sprintf("%s · %d + %s", locales.StudioTurns(cx), 2+2*n, locales.StudioExtraTurns(cx))
			}, On: f.kickoff.Get, OnChange: f.kickoff.Set}),
		)
	}}
	cycle := core.Show{When: func() bool { return f.canCycle() && f.cycling.Get() }, Then: func(cx *core.Scope) core.Node {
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
			phone.OrderBleed(phone.OrderSwitch{TestID: "studio-managed", Text: say(locales.StudioManaged), Note: f.cycleHint, On: f.managed.Get, OnChange: f.managed.Set}),
			when(f.managed.Get, func(*core.Scope) core.Node {
				return field("studio-objective", say(locales.StudioObjective), say(locales.StudioObjectiveHint), f.objective)
			}),
			number("studio-cycle-budget", say(locales.StudioBudgetUSD), func() string {
				if f.managed.Get() && f.candidate().Provider != "demo" {
					return locales.StudioManagedBudget(cx)
				}
				return locales.StudioCycleBudget(cx)
			}, f.cycleBudget),
			number("studio-cycle-turns", say(locales.StudioTurnCeiling), say(locales.StudioTurnCeilingHint), f.cycleTurns),
			number("studio-turn-minutes", say(locales.StudioTurnMinutes), func() string {
				if !f.managed.Get() {
					return locales.StudioTurnMinutesNoLimit(cx)
				}
				return locales.StudioTurnMinutesHint(cx, strconv.Itoa(f.company().TurnMinutes))
			}, f.turnMinutes),
			number("studio-check-minutes", say(locales.StudioCheckMinutes), func() string { return locales.StudioCheckMinutesHint(cx, strconv.Itoa(f.company().CheckMinutes)) }, f.checkMinutes),
			when(hasProject, func(*core.Scope) core.Node {
				return command("studio-design-check", locales.StudioDesignCheck, locales.StudioDesignCheckHint, f.designCheck)
			}),
			when(hasProject, func(*core.Scope) core.Node {
				return command("studio-signals", locales.StudioSignals, locales.StudioSignalsHint, f.signals)
			}),
			when(func() bool { return f.managed.Get() && hasProject() && f.candidate().Provider != "demo" }, func(*core.Scope) core.Node {
				return command("studio-quality-check", locales.StudioQualityCheck, locales.StudioQualityCheckHint, f.qualityCheck)
			}),
			toggle("studio-recruit-heads", locales.StudioRecruitHeads, nil, f.recruit),
			when(f.recruit.Get, func(*core.Scope) core.Node {
				return command("studio-head-models", locales.StudioHeadModels, locales.StudioHeadModelsHint, f.heads)
			}),
			when(f.managed.Get, func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 14}, Children: []core.Node{
					toggle("studio-auto-release", locales.StudioAutoRelease, nil, f.release),
					number("studio-auto-rounds", say(locales.StudioAutoRounds), say(locales.StudioAutoRoundsHint), f.rounds),
					number("studio-repairs", say(locales.StudioRepairs), func() string {
						return locales.StudioRepairsHint(cx, strconv.Itoa(protocol.MaxStudioRepairs), strconv.Itoa(f.company().Repairs))
					}, f.repairs),
					number("studio-watch-hours", say(locales.StudioWatchHours), say(locales.StudioWatchHoursHint), f.watch),
				}}
			}),
		)
	}}
	alone := func() bool { return !f.native.Get() && !f.swarm() }
	cycling := func() bool { return f.canCycle() && f.cycling.Get() }
	more := phone.Actions(cx,
		core.Show{When: func() bool { return alone() && f.room().id == "product" && !cycling() }, Then: func(cx *core.Scope) core.Node {
			return phone.OrderAction{TestID: "studio-deliver", Icon: lucide.Users, Text: say(locales.StudioFullDelivery), Disabled: offline(f.cannotDeliver), OnPress: func() { f.dispatch(true, false, false) }}
		}},
		core.Show{When: func() bool { return !cycling() }, Then: func(cx *core.Scope) core.Node {
			return phone.OrderAction{TestID: "studio-enqueue", Icon: lucide.ListPlus, Text: say(locales.StudioAddQueue), Disabled: offline(f.cannotQueue), OnPress: func() { f.dispatch(false, true, false) }}
		}},
		phone.OrderAction{TestID: "studio-save-plan", Icon: lucide.NotebookPen, Text: say(locales.StudioSavePlan), Disabled: f.cannotSave, OnPress: f.save},
		core.Show{When: f.continuing, Then: func(cx *core.Scope) core.Node {
			return phone.OrderAction{TestID: "studio-reset", Icon: lucide.FilePlus, Text: say(locales.StudioNew), OnPress: f.startOver}
		}},
	)
	body := phone.Column("studio-order-form", core.View{Children: []core.Node{
		to, brief,
		core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 12}}, Children: []core.Node{phone.Label(f.hint, phone.TypeMeta, colors.Faint, 0)}},
		phone.OrderRule(cx),
		phone.OrderAction{TestID: "studio-lead", Icon: lucide.UsersRound, Text: say(locales.StudioTeamLeader), Value: func() string {
			if f.swarm() {
				return locales.StudioSwarm(cx)
			}
			return f.candidate().Name + " · " + f.candidate().Provider
		}, Push: true, OnPress: func() { sheet.Set(leads) }},
		core.Show{When: func() bool { return f.lead.Get() == "new" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: 51, Right: phone.Inset, Bottom: 8}}, Children: []core.Node{homeConfigMenu(cx, app)}}
		}},
		phone.OrderRule(cx),
		inset(
			core.Show{When: alone, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
					phone.Label(say(locales.StudioSeats), phone.TypeMeta, colors.Muted, 1),
					core.Dynamic(func(cx *core.Scope) core.Node {
						var limits []int
						for n := 1; n <= f.company().Hires; n++ {
							limits = append(limits, n)
						}
						return phone.Segments(cx, "studio-limit-", limits, strconv.Itoa, strconv.Itoa, f.seats, f.setSeats)
					}),
				}}
			}},
			field("studio-criteria", say(locales.StudioCriteria), say(locales.StudioCriteriaHint), f.criteria),
			core.Show{When: hasProject, Then: func(*core.Scope) core.Node {
				return command("studio-check", locales.StudioCheck, locales.StudioCheckHint, f.check)
			}},
		),
		core.Show{When: func() bool { return !f.swarm() }, Then: func(cx *core.Scope) core.Node {
			return core.Group{phone.OrderRule(cx), phone.OrderSwitch{TestID: "studio-native", Icon: lucide.Network, Text: say(locales.StudioNative), Note: func() string {
				if f.native.Get() && f.candidate().Provider != "demo" {
					return locales.StudioNativeCost(cx)
				}
				return locales.StudioNativeNote(cx)
			}, On: f.native.Get, OnChange: f.native.Set}, native}
		}},
		core.Show{When: f.canCycle, Then: func(cx *core.Scope) core.Node {
			return core.Group{phone.OrderRule(cx), phone.OrderSwitch{TestID: "studio-cycle", Icon: lucide.GitBranch, Text: say(locales.StudioCycle), Note: say(locales.StudioCyclePlan), On: f.cycling.Get, OnChange: func(on bool) {
				f.objective.set("")
				f.managed.Set(false)
				f.cycling.Set(on)
			}}, cycle}
		}},
		phone.OrderRule(cx), more,
		core.Show{When: func() bool { return len(f.plans()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "studio-plans", Children: []core.Node{
				phone.SectionHeader(cx, say(locales.StudioPlans), func() string { return strconv.Itoa(len(f.plans())) }),
				core.View{Children: []core.Node{core.Each(f.plans, func(p studioPlan) string { return p.ID }, f.plan(func() { top.ScrollTo(core.Point{}, true) }))}},
			}}
		}},
	}})
	body.Ref = top
	return core.View{Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, say(locales.PhoneNewOrder), back, nil),
		body,
		core.Dynamic(func(cx *core.Scope) core.Node {
			run := phone.Button{TestID: "studio-assign", Kind: phone.Primary, Busy: game.Busy.Get, Disabled: offline(f.cannotDispatch), OnPress: func() { f.dispatch(false, false, false) }, Text: func() string {
				if !alone() {
					return locales.StudioSwarmRun(cx)
				}
				return locales.StudioAssign(cx)
			}}
			if cycling() {
				run = phone.Button{TestID: "studio-cycle-confirm", Kind: phone.Primary, Busy: game.Busy.Get, Disabled: offline(f.cannotCycle), OnPress: func() { f.dispatch(false, true, true) }, Text: say(locales.StudioCycleStart)}
			}
			return phone.Dock(cx,
				core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Direction: core.Row}, Children: []core.Node{phone.Picker(cx, "studio-project", lucide.Folder, f.projectName, core.Style{}, func() { sheet.Set(projects) })}},
				run)
		}),
		f.sheets(cx, sheet, departments, projects, leads),
	}}
}

// plan is an order saved for later: a press brings it back into the form, which loaded shows, and deleting it takes a second press.
func (f orderForm) plan(loaded func()) func(*core.Scope, func() studioPlan, func() int) core.Node {
	return func(cx *core.Scope, item func() studioPlan, _ func() int) core.Node {
		id, confirm := item().ID, core.NewSignal(cx, false)
		return core.Group{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
				phone.OrderRow{TestID: "studio-load-plan-" + id, Avatar: phone.Avatar{Name: func() string { return item().Brief }, Logo: lucide.NotebookPen}, Title: func() string { return item().Brief }, Detail: func() string { return f.planPlace(item()) }, OnPress: func() { f.loadPlan(item()); loaded() }},
			}},
			core.Show{When: confirm.Get, Then: func(cx *core.Scope) core.Node {
				return phone.TextAction(cx, "studio-delete-"+id, func() string { return locales.StudioConfirmDelete(cx) }, func() { f.deletePlan(id) })
			}, Else: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "studio-delete-" + id, Icon: lucide.Trash, Size: 20, Label: func() string { return locales.ActionDelete(cx) + ", " + item().Brief }, OnPress: func() { confirm.Set(true) }}
			}},
			core.View{Style: core.Style{Width: core.Pt(6)}},
		}}, phone.Hairline(cx, phone.TextEdge)}
	}
}

// sheets are the form's choices: a department on one of the company's floors, a project of the computer and a lead.
func (f orderForm) sheets(cx *core.Scope, sheet *core.Signal[int], departments, projects, leads int) core.Node {
	app, game := f.app, f.game
	shut := func() { sheet.Set(0) }
	of := func(kind int, title func(*core.Scope) string, children ...core.Node) core.Node {
		return phone.Sheet{TestID: fmt.Sprintf("studio-sheet-%d", kind), Open: func() bool { return sheet.Get() == kind }, OnClose: shut, Title: func() string { return title(cx) }, Children: children}
	}
	choice := func(id string, icon phone.Icon, text, value func() string, on func() bool, pick func()) core.Node {
		return phone.OrderAction{TestID: id, Icon: icon, Text: text, Value: value, Checked: on, OnPress: func() { shut(); pick() }}
	}
	var rows []core.Node
	for i, r := range rooms {
		if r.assignable() {
			named := func() studioRoom { return studioFloorRoom(f.company().Kind, r, f.floor.Get()) }
			rows = append(rows, choice("studio-room-"+r.id, func() *core.SVG { return studio.StationIcon(f.company().Kind, r.id, f.floor.Get())() }, func() string { return named().title(cx) }, func() string { return f.roomLead(named()) }, func() bool { return f.room().id == r.id }, func() { f.pickRoom(i) }))
		}
	}
	return core.Group{
		of(departments, locales.StudioDepartment,
			core.Show{When: func() bool { return f.floors() > 1 }, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node {
					levels := make([]int, f.floors())
					for i := range levels {
						levels[i] = i
					}
					name := func(level int) string { return fmt.Sprintf("%dF", level+1) }
					return core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 8}}, Children: []core.Node{phone.Segments(cx, "studio-floor-", levels, name, name, f.floor.Get, f.pickFloor)}}
				})
			}},
			phone.Actions(cx, rows...)),
		of(projects, locales.HomeProject, core.Show{When: f.linking.Get, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10, Padding: core.Symmetric(4, phone.Inset)}, Children: []core.Node{
				shellkit.PathField(cx, app, f.path, "studio-project-path", func() string { return locales.ShellFolderPlaceholder(cx) }),
				phone.Buttons(
					phone.Button{TestID: "studio-close-project", Grow: true, Text: func() string { return locales.ActionCancel(cx) }, OnPress: func() { f.linking.Set(false) }},
					phone.Button{TestID: "studio-link-project", Kind: phone.Primary, Grow: true, Text: func() string { return locales.ShellAddProject(cx) }, Busy: game.Busy.Get, Disabled: func() bool { return strings.TrimSpace(f.path.Get()) == "" || !phone.Online(app) }, OnPress: f.link},
				),
			}}
		}, Else: func(cx *core.Scope) core.Node {
			picked := func(id string) func() bool { return func() bool { return f.project.Get() == id } }
			return phone.Actions(cx,
				choice("studio-practice", lucide.Folder, func() string { return locales.StudioPractice(cx) }, nil, picked(""), func() { f.pickProject("") }),
				core.Each(app.Projects.Get, func(p protocol.Project) string { return p.ID }, func(cx *core.Scope, p func() protocol.Project, _ func() int) core.Node {
					id := p().ID
					return choice("studio-project-"+id, lucide.Folder, func() string { return p().Name }, func() string { return p().Path }, picked(id), func() { f.pickProject(id) })
				}),
				phone.OrderAction{TestID: "studio-add-project", Icon: lucide.FolderPlus, Text: func() string { return locales.ShellAddProject(cx) }, OnPress: func() { f.linking.Set(true) }},
			)
		}}),
		of(leads, locales.StudioTeamLeader, phone.Actions(cx,
			choice("studio-demo", lucide.UserRound, f.leadName, func() string { return locales.StudioDemo(cx) }, func() bool { return f.lead.Get() == "demo" }, func() { f.pickLead("demo") }),
			choice("studio-new-lead", lucide.Plus, func() string { return locales.StudioHire(cx) }, func() string { return app.Home.Config.Get().Provider }, func() bool { return f.lead.Get() == "new" }, func() { f.pickLead("new") }),
			choice("studio-swarm", lucide.Users, func() string { return locales.StudioSwarm(cx) }, nil, f.swarm, func() { f.pickLead(studioSwarmLead) }),
			core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
				id := b().ID
				return phone.OrderAction{TestID: "studio-bot-" + id, Icon: lucide.Bot, Text: func() string { return b().Name }, Value: func() string { return b().Provider }, Checked: func() bool { return f.lead.Get() == id }, Disabled: func() bool { return b().Paused }, OnPress: func() { shut(); f.pickLead(id) }}
			}),
		)),
	}
}
