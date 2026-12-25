//go:build !js

// Package cronwake keeps robfig cron triggers on time across system sleep. A cron waits for its next entry with one Go timer, and on darwin Go timers do not advance while the host sleeps, so a fire due during sleep would run late by the time spent asleep, and every later fire would follow that stale timer. Watch reads the wall clock on a short tick and Reconcile catches the cron up (Cindy's SUSPEND_GAP_MS tick scheduling).
package cronwake

import (
	"context"
	"time"

	"github.com/robfig/cron/v3"
)

// Tick is how often Watch reads the wall clock; a fire missed by more than one tick is caught up.
const Tick = 30 * time.Second

// SuspendGap is how much later than Tick a reading may arrive before the host counts as having slept in between.
const SuspendGap = 30 * time.Second

// wallNow strips the monotonic reading, so elapsed time includes any system sleep.
func wallNow() time.Time { return time.Now().Round(0) }

// Slept reports whether a tick read at now, after the one read at prev, spanned a system sleep.
func Slept(prev, now time.Time) bool { return now.Sub(prev) > Tick+SuspendGap }

// Watch calls reconcile with the wall-clock time every Tick until ctx ends, with whether the host slept since the previous tick.
func Watch(ctx context.Context, reconcile func(now time.Time, slept bool)) {
	t := time.NewTicker(Tick)
	defer t.Stop()
	prev := wallNow()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := wallNow()
		reconcile(now, Slept(prev, now))
		prev = now
	}
}

// Reconcile catches the cron up at now. An entry whose fire is more than Tick in the past missed it while the host slept: its job is returned to run once (missed fires are not replayed one by one). Missed entries, and every entry after a sleep, are added again so their next fire is computed from now and the cron's timer is re-armed. entries maps the caller's keys to entry IDs and is updated in place; the caller holds the lock that guards it and runs the returned jobs after releasing it.
func Reconcile(c *cron.Cron, entries map[string]cron.EntryID, now time.Time, slept bool) []cron.Job {
	if len(entries) == 0 {
		return nil
	}
	// Snapshot all entries once (O(N)) instead of calling c.Entry(id) per key (O(N^2) + N channel round-trips).
	all := c.Entries()
	if !slept {
		anyLate := false
		for i := range all {
			if !all[i].Next.IsZero() && now.Sub(all[i].Next) > Tick {
				anyLate = true
				break
			}
		}
		if !anyLate {
			return nil
		}
	}
	byID := make(map[cron.EntryID]cron.Entry, len(all))
	for i := range all {
		byID[all[i].ID] = all[i]
	}
	var missed []cron.Job
	for key, id := range entries {
		e, ok := byID[id]
		if !ok || !e.Valid() {
			continue
		}
		late := !e.Next.IsZero() && now.Sub(e.Next) > Tick
		if !late && !slept {
			continue
		}
		c.Remove(id)
		entries[key] = c.Schedule(e.Schedule, e.Job)
		if late {
			missed = append(missed, e.Job)
		}
	}
	return missed
}
