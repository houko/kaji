package modals

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// searchBody is what a phone sheet with a search field holds under its title. It is as tall as the sheet may get, so that the field stays where it is while the results under it come and go.
func searchBody(cx *core.Scope, id string, children ...core.Node) core.Node {
	env := cx.Env()
	return core.View{TestID: id, StyleFunc: func() core.Style {
		window, safe, keyboard := env.Window().Height, env.SafeArea(), max(env.KeyboardHeight(), 0)
		// The handle, the title and the sheet's own padding take 80 points of it.
		room := min(window*9/10, window-keyboard-safe.Top) - max(safe.Bottom-keyboard, 0) - 80
		return core.Style{MinHeight: core.Pt(max(room, 0))}
	}, Children: children}
}

// searchLine stands where a list has nothing: that it is being asked for, or what is missing.
func searchLine(cx *core.Scope, busy func() bool, text func() string) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{MinHeight: core.Pt(phone.Target), JustifyContent: core.JustifyCenter, AlignItems: core.AlignStart, Padding: core.Symmetric(8, phone.Inset)}, Children: []core.Node{
		core.Show{When: busy, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }, Else: func(*core.Scope) core.Node {
			line := phone.Label(text, phone.TypeBody, colors.Muted, 0)
			line.LiveRegion = core.LiveRegionPolite
			return line
		}},
	}}
}

// searchRow is one result: what it is, with aside at the end of its first line, and what else tells it apart in lines.
type searchRow struct {
	TestID   string
	Mark     core.Node
	Title    func() string
	Aside    func() string
	Lines    []core.Node
	Detail   func() string
	Busy     func() bool
	Disabled func() bool
	OnPress  func()
}

func (r searchRow) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	busy := func() bool { return r.Busy != nil && r.Busy() }
	text := append([]core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: []core.Node{
		phone.Label(r.Title, phone.TypeLabel.Merge(phone.Grow), colors.Text, 1),
		phone.Label(r.Aside, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), colors.Faint, 1),
	}}}, r.Lines...)
	return core.Group{base.Button{TestID: r.TestID, LabelFunc: func() string { return r.Title() + ", " + r.Detail() }, Busy: r.Busy, Disabled: r.Disabled, OnPress: func(core.PressEvent) { r.OnPress() },
		Style: core.Style{Direction: core.Row, Gap: 13, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(9, phone.Inset)},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(cx, -2)}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(21), Height: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
				core.Show{When: busy, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }, Else: func(*core.Scope) core.Node { return r.Mark }},
			}},
			core.View{Style: phone.Grow, Children: text},
		}}, phone.Hairline(cx, phone.LabelEdge)}
}

// searchDate is when something was, as short as it can be said: the time today, yesterday, the weekday within the week, then the date, with its year once that is over.
func searchDate(cx *core.Scope, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	now := cx.WallTime()
	at = at.In(now.Location())
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	skeleton := "MMMd"
	switch {
	case !at.Before(midnight):
		skeleton = "jm"
	case !at.Before(midnight.AddDate(0, 0, -1)):
		return locales.PhSpaceYesterday(cx)
	case !at.Before(midnight.AddDate(0, 0, -6)):
		skeleton = "E"
	case at.Year() != now.Year():
		skeleton = "yMMMd"
	}
	return i18n.FormatDate(i18n.WithHourCycle(cx, i18n.Language(cx)), at, i18n.DateOptions{Skeleton: skeleton})
}
