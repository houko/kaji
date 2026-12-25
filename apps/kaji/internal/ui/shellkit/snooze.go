package shellkit

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WakeLabel names a snooze wake time the way the menu and the row show it: a clock time today, "Tomorrow 09:00", or a date and time.
func WakeLabel(cx *core.Scope, t, now time.Time) string {
	t = t.In(now.Location())
	clock := t.Format("15:04")
	switch state.SnoozeWakeKind(t, now) {
	case state.WakeToday:
		return clock
	case state.WakeTomorrow:
		return locales.InboxWakeTomorrow(cx, clock)
	}
	return locales.InboxWakeDate(cx, strconv.Itoa(int(t.Month())), strconv.Itoa(t.Day()), clock)
}

// SnoozedLabel is a snoozed row's wake time, "" when the workspace is not snoozed.
func SnoozedLabel(cx *core.Scope, w protocol.Workspace) string {
	switch {
	case w.SnoozedUntil == nil:
		return ""
	case protocol.IsSnoozeIndefinite(w.SnoozedUntil):
		return locales.InboxSnoozeIndefinite(cx)
	}
	return WakeLabel(cx, *w.SnoozedUntil, time.Now())
}

// SnoozeItems are the snooze choices for a workspace, each showing the wake time it saves, for the sidebar's and Home's Snooze menus. They are built when the menu opens, so the time shown is the time saved; Wake now joins them while the workspace is snoozed. A choice snoozes the workspaces targets returns (nil: the workspace alone) in one step that Undo takes back.
func SnoozeItems(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, targets func() []string, onChosen func()) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		now := time.Now()
		ws := core.Untracked(cx, item)
		ids := []string{ws.ID}
		if targets != nil {
			ids = targets()
		}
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
			nodes = append(nodes, motion.MenuItem{
				TestID:   "ws-wake-" + ws.ID,
				TextFunc: func() string { return locales.InboxWakeNow(cx) },
				Icon:     lucide.Sunrise,
				OnSelect: choose(func() { app.WakeWorkspace(ws.ID) }),
			}, ui.MenuSeparator{})
		}
		for _, p := range state.SnoozePresets(now) {
			preset := p
			nodes = append(nodes, motion.MenuItem{
				TestID:   "ws-snooze-" + preset.ID + "-" + ws.ID,
				TextFunc: func() string { return snoozePresetName(cx, preset.ID) },
				Trailing: core.Text{Content: WakeLabel(cx, preset.Until, now), MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: theme.Colored(colors.Muted)},
				OnSelect: choose(func() {
					if !preset.Until.After(time.Now()) {
						app.NotifyError(locales.InboxSnoozeInvalid(cx))
						return
					}
					app.Shell.SnoozeWorkspaces(ids, preset.Until, false)
				}),
			})
		}
		nodes = append(nodes,
			motion.MenuItem{
				TestID:   "ws-snooze-indefinite-" + ws.ID,
				TextFunc: func() string { return locales.InboxSnoozeIndefinite(cx) },
				OnSelect: choose(func() { app.Shell.SnoozeWorkspaces(ids, time.Time{}, true) }),
			},
			ui.MenuSeparator{},
			motion.MenuItem{
				TestID:   "ws-snooze-custom-" + ws.ID,
				TextFunc: func() string { return locales.InboxSnoozeCustom(cx) },
				Icon:     lucide.CalendarClock,
				OnSelect: choose(func() { app.Shell.SnoozeCustomWS.Set(ws.ID) }),
			},
		)
		return core.Group(nodes)
	})
}

// snoozePresetName names a quick snooze choice.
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
