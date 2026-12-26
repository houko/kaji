package forms

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// SearchDate is when something was, as short as it can be said: the time today, yesterday, the weekday within the week, then the date, with its year once that is over.
func SearchDate(cx *core.Scope, at time.Time) string {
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
