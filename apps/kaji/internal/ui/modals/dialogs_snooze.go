package modals

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// snoozeCustomDialog picks a custom wake time (Cindy task inbox custom snooze, T3 Code CustomSnoozeDialog).
func snoozeCustomDialog(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	return timeDialog(cx, formdata.TimeChoice{
		ID: "snooze-custom", Subject: sh.SnoozeCustomWS,
		Title:  func() string { return locales.InboxSnoozeCustomTitle(cx) },
		Action: func() string { return locales.InboxSnooze(cx) },
		Save:   func(ws string, t time.Time) { sh.SnoozeWorkspaces([]string{ws}, t, false) },
	})
}

// sendLaterDialog picks a custom time for the composer's message.
func sendLaterDialog(cx *core.Scope, app *state.AppState) core.Node {
	return timeDialog(cx, formdata.TimeChoice{
		ID: "send-later", Subject: app.Shell.SendLaterSession,
		Title:  func() string { return locales.LaterCustomTitle(cx) },
		Action: func() string { return locales.LaterSchedule(cx) },
		Save:   app.SendLater,
	})
}

// timeDialog picks a time within a year. It opens on tomorrow at 09:00 and saves nothing that has passed or lies more than a year ahead.
func timeDialog(cx *core.Scope, choice formdata.TimeChoice) core.Node {
	colors := ui.ColorsOf(cx)
	day := core.NewSignalFunc(cx, base.DateValue{}, nil)
	clock := core.NewSignal(cx, base.TimeOfDay{Hour: 9})
	cx.Effect(func() {
		if choice.Subject.Get() == "" {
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
	closeDialog := func() { choice.Subject.Set("") }
	save := func() {
		if !valid() {
			return
		}
		subject, at := choice.Subject.GetUntracked(), wake()
		closeDialog()
		choice.Save(subject, at)
	}
	disabled := func(d time.Time) bool {
		now := time.Now()
		today := base.NewDate(now.Year(), now.Month(), now.Day(), base.TimeOfDay{})
		return d.Before(today) || d.Sub(today) > protocol.MaxSnoozeAhead
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.TimeSheet(cx, choice, day, clock, disabled, valid, closeDialog, save)
	}
	return motion.Dialog{
		TestID:    choice.ID + "-dialog",
		Open:      func() bool { return choice.Subject.Get() != "" },
		TitleFunc: choice.Title,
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
						TestID:          choice.ID + "-calendar",
						Value:           day.Get,
						OnChange:        day.Set,
						DisabledMatcher: disabled,
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Textf(func() string { return locales.InboxSnoozeTime(cx) }, 12.5, ui.Medium, colors.Muted),
							ui.TimeField{
								TestID:   choice.ID + "-time",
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
								TestID:   choice.ID + "-save",
								TextFunc: choice.Action,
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
