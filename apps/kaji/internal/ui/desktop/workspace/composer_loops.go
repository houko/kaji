package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// loopChip is the session's loops in the composer's tray. A single loop can be stopped right there; several are stopped one by one in the drawer.
func loopChip(cx *core.Scope, app *state.AppState, loops func() []protocol.Schedule, active func() bool, toggle func()) core.Node {
	return core.Show{
		When: func() bool { return len(loops()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: []core.Node{
				trackPill(cx, "tray-loop", lucide.Repeat, func() string { return workspace.LoopTitle(cx, loops()) }, active, func() bool { return false }, toggle),
				core.Show{
					When: func() bool { return len(loops()) == 1 && app.HasLoops() },
					Then: func(cx *core.Scope) core.Node {
						return motion.IconButton{TestID: "tray-loop-stop", Icon: lucide.CircleStop, Size: 24, IconSize: 13,
							LabelFunc: func() string { return locales.LoopStop(cx) },
							OnPress: func() {
								if list := core.Untracked(cx, loops); len(list) == 1 {
									app.StopLoop(list[0].ID)
								}
							},
						}
					},
				},
			}}
		},
	}
}

// loopDrawer lists the session's loops with what they send, how far they are, and Pause and Stop.
func loopDrawer(cx *core.Scope, app *state.AppState, loops func() []protocol.Schedule) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "loop-drawer",
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(6, 16), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{core.Scroll{
			Style: core.Style{MaxHeight: core.Pt(220)},
			Children: []core.Node{core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
				core.Each(loops, func(sc protocol.Schedule) string { return sc.ID }, func(cx *core.Scope, item func() protocol.Schedule, _ func() int) core.Node {
					return loopRow(cx, app, item)
				}),
			}}},
		}},
	}
}

// splitLoops lists the loops of the session in the split, which has no tray, above its composer.
func splitLoops(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	loops := func() []protocol.Schedule { return app.Loops(sessionID()) }
	return core.Show{When: func() bool { return len(loops()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(640)}, Children: []core.Node{loopDrawer(cx, app, loops)}}
	}}
}

func loopRow(cx *core.Scope, app *state.AppState, item func() protocol.Schedule) core.Node {
	colors := ui.ColorsOf(cx)
	id := core.Untracked(cx, item).ID
	paused := func() bool { return item().Paused }
	return core.View{
		TestID: "loop-row-" + id,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.View{Style: core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1), Gap: 1, Padding: core.Symmetric(3, 4)}, Children: []core.Node{
				core.Text{TestID: "loop-prompt-" + id, ContentFunc: func() string { return item().Prompt }, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)},
				core.Text{TestID: "loop-detail-" + id, ContentFunc: func() string { return workspace.LoopDetail(cx, item(), cx.WallTime()) }, MaxLines: 2, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted)},
			}},
			motion.Action{
				TestID: "loop-pause-" + id,
				TextFunc: func() string {
					if paused() {
						return locales.SchedulesResume(cx)
					}
					return locales.SchedulesPause(cx)
				},
				Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				OnPress: func() { sc := core.Untracked(cx, item); app.SetSchedulePaused(sc, !sc.Paused) },
			},
			core.Show{When: app.HasLoops, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "loop-stop-" + id, TextFunc: func() string { return locales.LoopStop(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.StopLoop(id) }}
			}},
		},
	}
}
