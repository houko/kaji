package workspace

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// headerAutomations is ⏱n in the header: how many schedules are bound to the workspace, none showing while there are none. It opens their next runs, each paused or run at once in place, and Automations.
func headerAutomations(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	schedules := core.NewMemoFunc(cx, func() []protocol.Schedule {
		return state.WorkspaceSchedules(app.Schedules.Get(), app.Sessions.Get(), app.SelectedWorkspaceID.Get())
	}, nil)
	count := func() string { return strconv.Itoa(len(schedules.Get())) }
	return core.Show{
		When: func() bool { return len(schedules.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			return ui.Popover{
				TestID:       "ws-automations",
				Open:         open.Get,
				OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				Placement:    core.PlaceBottom,
				Align:        core.AlignEnd,
				LabelFunc:    func() string { return locales.WorkspaceAutomations(cx, len(schedules.Get())) },
				Trigger: ui.Button{
					Icon:     lucide.Timer,
					TextFunc: count,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
				},
				Style: core.Style{Padding: core.All(6), Gap: 2, MinWidth: core.Pt(300)},
				Children: []core.Node{
					core.Each(schedules.Get, func(sc protocol.Schedule) string { return sc.ID },
						func(cx *core.Scope, item func() protocol.Schedule, _ func() int) core.Node {
							return headerAutomationRow(cx, app, item)
						}),
					core.View{
						Style:     core.Style{Height: core.Pt(1), Margin: core.Symmetric(4, 0)},
						StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
					},
					motion.Action{
						TestID:   "ws-automations-open",
						TextFunc: func() string { return locales.WorkspaceAutomationsOpen(cx) },
						Icon:     lucide.ArrowRight,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress: func() {
							open.Set(false)
							app.OpenAutomations(state.AutomationsSchedules)
						},
					},
				},
			}
		},
	}
}

// headerAutomationRow is one bound schedule: its name, when it runs next or that it is paused, Run now and Pause or Resume.
func headerAutomationRow(cx *core.Scope, app *state.AppState, item func() protocol.Schedule) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().ID
	next := func() string {
		sc := item()
		switch {
		case sc.Paused:
			return locales.SchedulesStatusPaused(cx)
		case sc.NextRunAt != nil:
			return locales.SchedulesNextRunAt(cx, sc.NextRunAt.Local().Format("01-02 15:04"))
		}
		return ""
	}
	return core.View{
		TestID: "ws-automation-" + id,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 6)},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}, StyleFunc: theme.Colored(colors.Text)},
					core.Text{TestID: "ws-automation-next-" + id, ContentFunc: next, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Muted)},
				},
			},
			motion.IconButton{
				TestID:    "ws-automation-run-" + id,
				Icon:      lucide.Play,
				Size:      26,
				IconSize:  13,
				LabelFunc: func() string { return locales.SchedulesRunNow(cx) },
				OnPress:   func() { app.RunScheduleNow(id) },
			},
			motion.IconButton{
				TestID: "ws-automation-pause-" + id,
				Icon: func() *core.SVG {
					if item().Paused {
						return lucide.CirclePlay()
					}
					return lucide.Pause()
				},
				Size:     26,
				IconSize: 13,
				LabelFunc: func() string {
					if item().Paused {
						return locales.SchedulesResume(cx)
					}
					return locales.SchedulesPause(cx)
				},
				OnPress: func() { app.SetSchedulePaused(item(), !item().Paused) },
			},
		},
	}
}
