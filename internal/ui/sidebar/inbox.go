package sidebar

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// inboxMode reports whether the sidebar shows the inbox (tracked).
func inboxMode(app *state.AppState) bool {
	return app.Shell.SidebarMode.Get() == state.SidebarModeInbox
}

// modeToggle switches the sidebar between the workspace list and the inbox (Cindy task inbox mode switch).
func modeToggle(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	return ui.IconButton{
		TestID:   "btn-sidebar-inbox",
		Icon:     lucide.Inbox,
		Selected: func() bool { return inboxMode(app) },
		LabelFunc: func() string {
			if inboxMode(app) {
				return locales.SidebarModeList(cx)
			}
			return locales.SidebarModeInbox(cx)
		},
		OnPress: func() {
			next := state.SidebarModeInbox
			if inboxMode(app) {
				next = state.SidebarModeList
			}
			sh.InboxFrozen.Set(nil)
			_ = sh.SidebarMode.Set(next)
		},
	}
}

// inboxSectionTitle names an inbox section.
func inboxSectionTitle(cx *core.Scope, name string) string {
	switch name {
	case state.InboxNeedsYou:
		return locales.InboxNeedsYou(cx)
	case state.InboxWorking:
		return locales.InboxWorking(cx)
	case state.InboxSnoozed:
		return locales.InboxSnoozed(cx)
	}
	return locales.InboxDone(cx)
}

// allClear is the quiet state of an empty Needs you section.
func allClear(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "inbox-all-clear",
		Style:  core.Style{AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(14, 8)},
		Children: []core.Node{
			ui.Icon(lucide.Coffee, 18, colors.Faint),
			ui.Textf(func() string { return locales.InboxAllClear(cx) }, 12.5, ui.Medium, colors.Muted),
			ui.Textf(func() string { return locales.InboxAllClearDetail(cx) }, 11.5, ui.Regular, colors.Faint),
		},
	}
}

// wakeLabel names a snooze wake time the way the menu and the row show it: a clock time today, "Tomorrow 09:00", or a date and time.
func wakeLabel(cx *core.Scope, t, now time.Time) string {
	t = t.In(now.Location())
	clock := t.Format("15:04")
	switch state.SnoozeWakeKind(t, now) {
	case state.WakeToday:
		return clock
	case state.WakeTomorrow:
		return locales.InboxWakeTomorrow(cx, clock)
	}
	return locales.InboxWakeDate(cx, fmt.Sprint(int(t.Month())), fmt.Sprint(t.Day()), clock)
}

// snoozedLabel is a snoozed row's wake time, "" when the workspace is not snoozed.
func snoozedLabel(cx *core.Scope, w protocol.Workspace) string {
	switch {
	case w.SnoozedUntil == nil:
		return ""
	case protocol.IsSnoozeIndefinite(w.SnoozedUntil):
		return locales.InboxSnoozeIndefinite(cx)
	}
	return wakeLabel(cx, *w.SnoozedUntil, time.Now())
}

// snoozeItems are the snooze choices for a workspace, each showing the wake time it saves. They are built when the menu opens, so the time shown is the time saved; Wake now joins them while the workspace is snoozed.
func snoozeItems(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, onChosen func()) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		now := time.Now()
		ws := core.Untracked(cx, item)
		choose := func(fn func()) func() {
			return func() {
				fn()
				if onChosen != nil {
					onChosen()
				}
			}
		}
		nodes := []core.Node{}
		if ws.IsSnoozed(now) {
			nodes = append(nodes, ui.MenuItem{
				TestID:   "ws-wake-" + ws.ID,
				TextFunc: func() string { return locales.InboxWakeNow(cx) },
				Icon:     lucide.Sunrise,
				OnSelect: choose(func() { app.WakeWorkspace(ws.ID) }),
			}, ui.MenuSeparator{})
		}
		for _, p := range state.SnoozePresets(now) {
			preset := p
			nodes = append(nodes, ui.MenuItem{
				TestID:   "ws-snooze-" + preset.ID + "-" + ws.ID,
				TextFunc: func() string { return snoozePresetName(cx, preset.ID) },
				Trailing: core.Text{Content: wakeLabel(cx, preset.Until, now), MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: ui.Colored(colors.Muted)},
				OnSelect: choose(func() {
					if !preset.Until.After(time.Now()) {
						app.NotifyError(locales.InboxSnoozeInvalid(cx))
						return
					}
					app.SnoozeWorkspace(ws.ID, preset.Until, false)
				}),
			})
		}
		nodes = append(nodes,
			ui.MenuItem{
				TestID:   "ws-snooze-indefinite-" + ws.ID,
				TextFunc: func() string { return locales.InboxSnoozeIndefinite(cx) },
				OnSelect: choose(func() { app.SnoozeWorkspace(ws.ID, time.Time{}, true) }),
			},
			ui.MenuSeparator{},
			ui.MenuItem{
				TestID:   "ws-snooze-custom-" + ws.ID,
				TextFunc: func() string { return locales.InboxSnoozeCustom(cx) },
				Icon:     lucide.CalendarClock,
				OnSelect: choose(func() { app.Shell.SnoozeCustomWS.Set(ws.ID) }),
			},
		)
		return core.Group(nodes)
	})
}

func snoozePresetName(cx *core.Scope, id string) string {
	switch id {
	case state.SnoozeOneHour:
		return locales.InboxSnoozeOneHour(cx)
	case state.SnoozeThreeHours:
		return locales.InboxSnoozeThreeHours(cx)
	case state.SnoozeTonight:
		return locales.InboxSnoozeTonight(cx)
	case state.SnoozeTomorrow:
		return locales.InboxSnoozeTomorrow(cx)
	}
	return locales.InboxSnoozeNextWeek(cx)
}

// snoozeSubmenu is the row context menu's Snooze entry.
func snoozeSubmenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	return ui.Submenu{
		TestID:   "ws-menu-snooze-" + item().ID,
		Text:     locales.InboxSnooze(cx),
		Icon:     lucide.AlarmClock,
		Back:     locales.ShellBack(cx),
		Children: []core.Node{snoozeItems(cx, app, item, nil)},
	}
}

// inboxActionable reports whether rows of an inbox section offer Snooze and Done; Done rows are archived and offer neither.
func inboxActionable(section string) bool {
	return section == state.InboxNeedsYou || section == state.InboxWorking || section == state.InboxSnoozed
}

// inboxRow frames a workspace row with the inbox's actions at its end: Snooze and Done (Wake now lives in the Snooze menu of a snoozed row) while the pointer is on the row, the row is open or its snooze menu is open, the status dot otherwise. The frame takes over the row's look, so the actions sit on the row's highlight, and their place stays reserved so the row's text never reflows under the pointer. Resting on Done freezes the inbox layout, so rows do not move under the pointer (Cindy taskInboxPlacement freezeInboxLayout).
func inboxRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, section func() string, row base.Button, dot core.Node, isSelected func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	hovered := core.NewSignal(cx, false)
	menuOpen := core.NewSignal(cx, false)
	overDone := core.NewSignal(cx, false)
	releaseFreeze := func() {
		if overDone.GetUntracked() {
			overDone.Set(false)
			sh.FreezeInbox(false)
		}
	}
	// A row that moves while the pointer rests on its Done button unmounts without a mouse-leave, so the freeze ends with it.
	cx.Cleanup(releaseFreeze)
	look := row.StyleFunc
	row.StyleFunc = nil
	row.Style.FlexGrow = 1
	row.Style.CornerRadius = 0
	return core.View{
		Style:        core.Style{Direction: core.Row, AlignItems: core.AlignCenter, CornerRadius: 8, MinWidth: core.Pt(0)},
		StyleFunc:    look,
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		Children: []core.Node{
			row,
			core.View{
				Style: core.Style{Width: core.Pt(54), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 2, Padding: core.Edges{Right: 6}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool { return hovered.Get() || isSelected() || menuOpen.Get() },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								ui.Menu{
									TestID:       "ws-snooze-" + item().ID,
									LabelFunc:    func() string { return locales.InboxSnooze(cx) },
									Open:         menuOpen.Get,
									OnOpenChange: func(o bool, _ base.Reason) { menuOpen.Set(o) },
									// The menu owns the trigger's press, so the face is a plain view (https://github.com/nsgo-dev/nsgo/issues/2978).
									Face: core.View{
										Style:    core.Style{Width: core.Pt(22), Height: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
										Children: []core.Node{ui.Icon(lucide.AlarmClock, 14, colors.Muted)},
									},
									Children: []core.Node{snoozeItems(cx, app, item, func() { menuOpen.Set(false) })},
								},
								core.Show{
									When: func() bool { return section() != state.InboxSnoozed },
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											OnMouseEnter: func(core.MouseEvent) {
												overDone.Set(true)
												sh.FreezeInbox(true)
											},
											OnMouseLeave: func(core.MouseEvent) { releaseFreeze() },
											Children: []core.Node{ui.IconButton{
												TestID:    "ws-done-" + item().ID,
												Icon:      lucide.Check,
												Size:      22,
												IconSize:  14,
												LabelFunc: func() string { return locales.InboxMarkDone(cx) },
												OnPress:   func() { sh.DoneWorkspace(item().ID) },
											}},
										}
									},
								},
							}
						},
						Else: func(*core.Scope) core.Node { return dot },
					},
				},
			},
		},
	}
}
