package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// dayLine stands above the entry that begins another day.
func (c *SessionConversation) dayLine(key string) core.Node {
	return core.Show{When: func() bool { return !c.days.Get()[key].IsZero() }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		rule := func() core.Node {
			return core.View{Style: core.Style{Height: core.Pt(1), FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }}
		}
		return core.View{TestID: "day-line", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(0, 8), Margin: core.Edges{Bottom: 14}}, Children: []core.Node{
			rule(),
			theme.Textf(func() string { return dayName(cx, c.days.Get()[key]) }, 12, ui.Regular, colors.Muted),
			rule(),
		}}
	}}
}

// dayName is a day as a conversation calls it: by name for today and yesterday, otherwise by its weekday and date.
func dayName(cx *core.Scope, at time.Time) string {
	now := cx.WallTime()
	switch DaysAgo(now, at) {
	case 0:
		return locales.ChatDayToday(cx)
	case 1:
		return locales.ChatDayYesterday(cx)
	}
	skeleton := "MMMEd"
	if at.Local().Year() != now.Local().Year() {
		skeleton = "yMMMEd"
	}
	return i18n.FormatDate(i18n.Language(cx), at.Local(), i18n.DateOptions{Skeleton: skeleton})
}

// replyTime says when a turn's last reply came, with the day unless it is today.
func replyTime(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	return core.Show{When: func() bool { return !row().Timestamp.IsZero() && !row().Item.Streaming }, Then: func(cx *core.Scope) core.Node {
		return core.Text{TestID: "reply-time", ContentFunc: func() string {
			at := row().Timestamp
			if DaysAgo(cx.WallTime(), at) == 0 {
				return MessageClock(at)
			}
			return MessageWhen(cx, at)
		}, MaxLines: 1, Style: core.Style{FontSize: 11, FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}
	}}
}
