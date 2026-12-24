package modals

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// snoozeCustomDialog picks a custom wake time within a year (Cindy task inbox custom snooze, T3 Code CustomSnoozeDialog). It opens on tomorrow at 09:00 and saves nothing that has passed or lies more than a year ahead.
func snoozeCustomDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	day := core.NewSignalFunc(cx, base.DateValue{}, nil)
	clock := core.NewSignal(cx, base.TimeOfDay{Hour: 9})
	cx.Effect(func() {
		if sh.SnoozeCustomWS.Get() == "" {
			return
		}
		tomorrow := time.Now().AddDate(0, 0, 1)
		day.Set(base.DateValue{Start: base.NewDate(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), base.TimeOfDay{})})
		clock.Set(base.TimeOfDay{Hour: 9})
	})
	// The calendar holds days at midnight UTC; the wake time is that day and clock in the local zone.
	wake := func() time.Time {
		d, c := day.Get().Start, clock.Get()
		if d.IsZero() {
			return time.Time{}
		}
		return time.Date(d.Year(), d.Month(), d.Day(), c.Hour, c.Minute, 0, 0, time.Local)
	}
	valid := func() bool { return state.ValidCustomSnooze(wake(), time.Now()) }
	closeDialog := func() { sh.SnoozeCustomWS.Set("") }
	save := func() {
		if !valid() {
			return
		}
		sh.SnoozeWorkspaces([]string{sh.SnoozeCustomWS.GetUntracked()}, wake(), false)
		closeDialog()
	}
	disabled := func(d time.Time) bool {
		now := time.Now()
		today := base.NewDate(now.Year(), now.Month(), now.Day(), base.TimeOfDay{})
		return d.Before(today) || d.Sub(today) > protocol.MaxSnoozeAhead
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return snoozeCustomSheet(cx, app, day, clock, disabled, valid, closeDialog, save)
	}
	return motion.Dialog{
		TestID:    "snooze-custom-dialog",
		Open:      func() bool { return sh.SnoozeCustomWS.Get() != "" },
		TitleFunc: func() string { return locales.InboxSnoozeCustomTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(260)},
				Children: []core.Node{
					ui.Calendar{
						TestID:          "snooze-custom-calendar",
						Value:           day.Get,
						OnChange:        day.Set,
						DisabledMatcher: disabled,
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Textf(func() string { return locales.InboxSnoozeTime(cx) }, 12.5, ui.Medium, colors.Muted),
							ui.TimeField{
								TestID:   "snooze-custom-time",
								Value:    clock.Get,
								OnChange: clock.Set,
								Label:    locales.InboxSnoozeTime(cx),
							},
						},
					},
					core.Show{
						When: func() bool { return !valid() },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string { return locales.InboxSnoozeInvalid(cx) }, 12, ui.Regular, colors.Danger)
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  closeDialog,
							},
							motion.Action{
								TestID:   "snooze-custom-save",
								TextFunc: func() string { return locales.InboxSnooze(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return !valid() },
								OnPress:  save,
							},
						},
					},
				},
			},
		},
	}
}
