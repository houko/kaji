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

// snoozeCustomDialog picks a custom wake time (Cindy task inbox custom snooze, T3 Code CustomSnoozeDialog).
func snoozeCustomDialog(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	return timeDialog(cx, timeChoice{
		id: "snooze-custom", subject: sh.SnoozeCustomWS,
		title:  func() string { return locales.InboxSnoozeCustomTitle(cx) },
		action: func() string { return locales.InboxSnooze(cx) },
		save:   func(ws string, t time.Time) { sh.SnoozeWorkspaces([]string{ws}, t, false) },
	})
}

// sendLaterDialog picks a custom time for the composer's message.
func sendLaterDialog(cx *core.Scope, app *state.AppState) core.Node {
	return timeDialog(cx, timeChoice{
		id: "send-later", subject: app.Shell.SendLaterSession,
		title:  func() string { return locales.LaterCustomTitle(cx) },
		action: func() string { return locales.LaterSchedule(cx) },
		save:   app.SendLater,
	})
}

// timeChoice is a dialog that picks a time for something: it is open while subject names what the time is for, and save gets that name with the time. Its test IDs start with id.
type timeChoice struct {
	id            string
	subject       *core.Signal[string]
	title, action func() string
	save          func(subject string, t time.Time)
}

// timeDialog picks a time within a year. It opens on tomorrow at 09:00 and saves nothing that has passed or lies more than a year ahead.
func timeDialog(cx *core.Scope, choice timeChoice) core.Node {
	colors := ui.ColorsOf(cx)
	day := core.NewSignalFunc(cx, base.DateValue{}, nil)
	clock := core.NewSignal(cx, base.TimeOfDay{Hour: 9})
	cx.Effect(func() {
		if choice.subject.Get() == "" {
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
	closeDialog := func() { choice.subject.Set("") }
	save := func() {
		if !valid() {
			return
		}
		subject, at := choice.subject.GetUntracked(), wake()
		closeDialog()
		choice.save(subject, at)
	}
	disabled := func(d time.Time) bool {
		now := time.Now()
		today := base.NewDate(now.Year(), now.Month(), now.Day(), base.TimeOfDay{})
		return d.Before(today) || d.Sub(today) > protocol.MaxSnoozeAhead
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return timeSheet(cx, choice, day, clock, disabled, valid, closeDialog, save)
	}
	return motion.Dialog{
		TestID:    choice.id + "-dialog",
		Open:      func() bool { return choice.subject.Get() != "" },
		TitleFunc: choice.title,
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
						TestID:          choice.id + "-calendar",
						Value:           day.Get,
						OnChange:        day.Set,
						DisabledMatcher: disabled,
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Textf(func() string { return locales.InboxSnoozeTime(cx) }, 12.5, ui.Medium, colors.Muted),
							ui.TimeField{
								TestID:   choice.id + "-time",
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
								TestID:   choice.id + "-save",
								TextFunc: choice.action,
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
