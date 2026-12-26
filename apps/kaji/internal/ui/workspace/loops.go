package workspace

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// LoopRuns is how far a loop is: the runs it had, of how many when they are limited.
func LoopRuns(cx *core.Scope, sc protocol.Schedule) string {
	if sc.MaxRuns > 0 {
		return locales.LoopRunsOf(cx, strconv.Itoa(sc.RunCount), strconv.Itoa(sc.MaxRuns))
	}
	return locales.LoopRuns(cx, sc.RunCount)
}

// LoopTitle is what the chip of a session's loops says: how far the loop is, or how many there are.
func LoopTitle(cx *core.Scope, loops []protocol.Schedule) string {
	switch len(loops) {
	case 0:
		return ""
	case 1:
		if loops[0].Paused {
			return locales.SchedulesStatusPaused(cx)
		}
		return LoopRuns(cx, loops[0])
	}
	return locales.LoopCount(cx, len(loops))
}

// LoopDetail is how a loop stands: its runs, when the next one starts and what else ends it.
func LoopDetail(cx *core.Scope, sc protocol.Schedule, now time.Time) string {
	clock := func(at time.Time) string {
		at = at.Local()
		if at.Sub(now) < 24*time.Hour && at.Day() == now.Local().Day() {
			return at.Format("15:04")
		}
		return at.Format("01-02 15:04")
	}
	parts := []string{LoopRuns(cx, sc)}
	switch {
	case sc.Paused:
		parts = append(parts, locales.SchedulesStatusPaused(cx))
	case sc.NextRunAt != nil:
		parts = append(parts, locales.SchedulesNextRunAt(cx, clock(*sc.NextRunAt)))
	}
	if sc.ExpiresAt != nil {
		parts = append(parts, locales.LoopEnds(cx, clock(*sc.ExpiresAt)))
	}
	if sc.Until != "" {
		parts = append(parts, locales.LoopUntil(cx, sc.Until))
	}
	return strings.Join(parts, " · ")
}
