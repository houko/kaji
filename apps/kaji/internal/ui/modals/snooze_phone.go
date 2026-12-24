package modals

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	calendar "github.com/nsgo-dev/nsgo/base/locales"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// snoozeCustomSheet is snoozeCustomDialog on a phone: a month as wide as the sheet, and the time under it.
func snoozeCustomSheet(cx *core.Scope, app *state.AppState, day *core.Signal[base.DateValue], clock *core.Signal[base.TimeOfDay], disabled func(time.Time) bool, valid func() bool, closeSheet, save func()) core.Node {
	colors := phone.ColorsOf(cx)
	timeLabel := func() string { return locales.InboxSnoozeTime(cx) }
	return phone.Sheet{TestID: "snooze-custom-dialog", Open: func() bool { return app.Shell.SnoozeCustomWS.Get() != "" }, OnClose: closeSheet, Title: func() string { return locales.InboxSnoozeCustomTitle(cx) }, Children: []core.Node{phone.Pad(10,
		phoneCalendar(cx, "snooze-custom-calendar", day.Get, day.Set, disabled),
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
			phone.Label(timeLabel, phone.TypeLabel, colors.Text, 1),
			base.TimeField{TestID: "snooze-custom-time", Label: timeLabel(), Value: clock.Get, OnChange: clock.Set,
				Style:     core.Style{Position: core.Relative, Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(phone.Target), Padding: core.Symmetric(0, 10)}.Merge(phone.Rounded(phone.RadiusButton)),
				StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), Color: colors.Text()} },
				// The part a digit goes into is lit, as a time has no caret.
				SegmentStyle: phone.TypeName.Merge(core.Style{Padding: core.Symmetric(4, 6), CornerRadius: 8}), SegmentStyleFunc: func() core.Style {
					return core.Style{Color: colors.Text(), Focus: &core.Style{Background: colors.AccentFill(), Color: colors.OnAccent()}}
				}, SeparatorStyle: phone.TypeName},
		}},
		core.Show{When: func() bool { return !valid() }, Then: func(cx *core.Scope) core.Node {
			return phone.Label(func() string { return locales.InboxSnoozeInvalid(cx) }, phone.TypeBody, colors.Danger, 0)
		}},
		phone.Button{TestID: "snooze-custom-save", Kind: phone.Primary, Text: func() string { return locales.InboxSnooze(cx) }, Disabled: func() bool { return !valid() }, OnPress: save},
	)}}
}

// phoneCalendar is ui.Calendar with days a finger can hit, whose own have a fixed size. It offers this year and the next.
func phoneCalendar(cx *core.Scope, id string, value func() base.DateValue, change func(base.DateValue), disabled func(time.Time) bool) core.Node {
	colors := phone.ColorsOf(cx)
	month := func(m int) string {
		return calendar.CalendarMonthName(cx, time.Date(2023, time.Month(max(m, 1)), 1, 0, 0, 0, 0, time.UTC))
	}
	const weekdays, weeks = 28, 6
	cell := core.Style{MinHeight: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Disabled: &core.Style{Opacity: core.Alpha(.35)}}.Merge(phone.Rounded(phone.RadiusButton))
	picked := func() *core.Style { return &core.Style{Background: colors.AccentFill(), Color: colors.OnAccent()} }
	year := time.Now().Year()
	return base.Calendar{TestID: id, Value: value, OnChange: change, CalendarConfig: base.CalendarConfig{
		DisabledMatcher: disabled, YearRange: [2]int{year, year + 2},
		PreviousLabel: calendar.CalendarPrevious(cx), NextLabel: calendar.CalendarNext(cx),
		HeaderStyle: core.Style{Margin: core.Symmetric(0, -8)},
		BodyStyle:   core.Style{Height: core.Pt(weekdays + weeks*phone.Target)},
		ItemStyle:   cell,
		ItemStyleOf: func(kind base.CalendarItemKind) core.Style {
			s := core.Style{Color: colors.Text(), Active: &core.Style{Background: colors.Raised()}, FocusVisible: ui.FocusRing(-2)}
			switch kind {
			case base.CalendarWeekday:
				return core.Style{MinHeight: core.Pt(weekdays), Disabled: &core.Style{Opacity: core.Alpha(1)}}
			case base.CalendarPrevious, base.CalendarNext:
				s.Width = core.Pt(phone.Target)
			case base.CalendarMonthToggle, base.CalendarYearToggle:
				s.Padding = core.Symmetric(0, 12)
			case base.CalendarDay:
				s.Selected = picked()
				s.Data = []core.DataStyle{{Name: "outside", Style: &core.Style{Color: colors.Faint()}}}
			default:
				s.Selected = picked()
			}
			return s
		},
		RenderItem: func(e base.CalendarEntry) core.Node {
			// A day takes its color from its cell, which follows the choice.
			switch e.Kind {
			case base.CalendarPrevious:
				return theme.Icon(lucide.ChevronLeft, 22, colors.Muted)
			case base.CalendarNext:
				return theme.Icon(lucide.ChevronRight, 22, colors.Muted)
			case base.CalendarMonthToggle:
				return core.Text{Content: month(e.Month), Style: phone.TypeButton}
			case base.CalendarYearToggle:
				return core.Text{Content: strconv.Itoa(e.Value), Style: phone.TypeButton}
			case base.CalendarWeekday:
				// The first of January 2023 was a Sunday.
				return phone.Label(func() string {
					return calendar.CalendarWeekday(cx, time.Date(2023, 1, 1+e.Value, 0, 0, 0, 0, time.UTC))
				}, phone.TypeMeta, colors.Muted, 1)
			case base.CalendarMonth:
				return core.Text{Content: month(e.Value), Style: phone.TypeLabel}
			}
			style := phone.TypeLabel
			if e.Today {
				style = phone.TypeButton
			}
			return core.Text{Content: strconv.Itoa(e.Value), Style: style}
		},
	}}
}
