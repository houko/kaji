package workspace

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// EverySecond is the time, which goes on while cx lives (tracked).
func EverySecond(cx *core.Scope) func() time.Time {
	now := core.NewSignal(cx, cx.WallTime())
	var tick func()
	tick = func() { now.Set(cx.WallTime()); cx.AfterFunc(time.Second, tick) }
	cx.AfterFunc(time.Second, tick)
	return now.Get
}

func PhoneClock(at time.Time) string { return at.Local().Format("15:04") }

// PhoneWhen is a day and a time, by name for today and yesterday.
func PhoneWhen(cx *core.Scope, at time.Time) string {
	switch DaysAgo(cx.WallTime(), at) {
	case 0:
		return locales.PhThreadToday(cx, PhoneClock(at))
	case 1:
		return locales.PhThreadYesterday(cx, PhoneClock(at))
	}
	at = at.Local()
	return locales.InboxWakeDate(cx, strconv.Itoa(int(at.Month())), strconv.Itoa(at.Day()), PhoneClock(at))
}

// DaysAgo counts the midnights between at and now.
func DaysAgo(now, at time.Time) int {
	now, at = now.Local(), at.Local()
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	return int(day(now).Sub(day(at)).Hours() / 24)
}
