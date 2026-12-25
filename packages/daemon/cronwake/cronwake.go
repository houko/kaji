//go:build !js

// Package cronwake keeps robfig cron triggers on time across system sleep. A cron waits for its next entry with one Go timer, and on darwin Go timers do not advance while the host sleeps, so a fire due during sleep would run late by the time spent asleep, and every later fire would follow that stale timer. Watch reads the wall clock on a short tick and Reconcile catches the cron up (Cindy's SUSPEND_GAP_MS tick scheduling).
package cronwake

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"
)

// Tick is how often Watch reads the wall clock; a fire missed by more than one tick is caught up.
const Tick = 30 * time.Second

// SuspendGap is how much later than Tick a reading may arrive before the host counts as having slept in between.
const SuspendGap = 30 * time.Second

const maxCronCacheEntries = 64

type entriesFingerprint struct {
	count int
	idMax cron.EntryID
	idXOR cron.EntryID
	idMix uint64
}

func fingerprintEntries(entries map[string]cron.EntryID) entriesFingerprint {
	var idMax, idXOR cron.EntryID
	var idMix uint64
	for _, id := range entries {
		idMax = max(idMax, id)
		idXOR ^= id
		idMix += uint64(id) * 0x9e3779b97f4a7c15
	}
	return entriesFingerprint{
		count: len(entries),
		idMax: idMax,
		idXOR: idXOR,
		idMix: idMix,
	}
}

type cronWakeState struct {
	c            *cron.Cron
	fp           entriesFingerprint
	earliestNext time.Time
}

var (
	hotCron0    atomic.Pointer[cronWakeState]
	hotCron1    atomic.Pointer[cronWakeState]
	cronCacheMu sync.RWMutex
	cronCache   = make(map[*cron.Cron]*cronWakeState, 4)
)

func loadCronWakeState(c *cron.Cron) *cronWakeState {
	if st := hotCron0.Load(); st != nil && st.c == c {
		return st
	}
	if st := hotCron1.Load(); st != nil && st.c == c {
		return st
	}
	cronCacheMu.RLock()
	st := cronCache[c]
	cronCacheMu.RUnlock()
	return st
}

func storeCronWakeState(st *cronWakeState) {
	cronCacheMu.Lock()
	if len(cronCache) >= maxCronCacheEntries {
		clear(cronCache)
	}
	cronCache[st.c] = st
	cronCacheMu.Unlock()
	if h0 := hotCron0.Load(); h0 == nil || h0.c == st.c {
		hotCron0.Store(st)
	} else {
		hotCron1.Store(st)
	}
}

func deleteCronWakeState(c *cron.Cron) {
	if h0 := hotCron0.Load(); h0 != nil && h0.c == c {
		hotCron0.Store(nil)
	}
	if h1 := hotCron1.Load(); h1 != nil && h1.c == c {
		hotCron1.Store(nil)
	}
	cronCacheMu.Lock()
	delete(cronCache, c)
	cronCacheMu.Unlock()
}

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
	var fp entriesFingerprint
	if !slept {
		fp = fingerprintEntries(entries)
		if st := loadCronWakeState(c); st != nil && st.fp == fp && !st.earliestNext.IsZero() && now.Sub(st.earliestNext) <= Tick {
			return nil
		}
	}
	// Snapshot all entries once (O(N)) instead of calling c.Entry(id) per key (O(N^2) + N channel round-trips).
	all := c.Entries()
	if !slept {
		var earliest time.Time
		hasZero := false
		anyLate := false
		for i := range all {
			next := all[i].Next
			if next.IsZero() {
				hasZero = true
				continue
			}
			if earliest.IsZero() || next.Before(earliest) {
				earliest = next
			}
			if now.Sub(next) > Tick {
				anyLate = true
				break
			}
		}
		if !anyLate {
			if !hasZero && !earliest.IsZero() {
				storeCronWakeState(&cronWakeState{c: c, fp: fp, earliestNext: earliest})
			}
			return nil
		}
	}
	deleteCronWakeState(c)

	if len(all) == 0 {
		return nil
	}

	// Build a compact ID -> index lookup without copying ~104-byte cron.Entry values into a map.
	minID, maxID := all[0].ID, all[0].ID
	for i := 1; i < len(all); i++ {
		id := all[i].ID
		if id < minID {
			minID = id
		}
		if id > maxID {
			maxID = id
		}
	}
	span := int(maxID-minID) + 1
	var stackIdx [512]int32
	var denseIdx []int32
	var sparseIdx map[cron.EntryID]int
	if minID >= 0 && span > 0 && span <= max(len(all)*2, len(stackIdx)) {
		if span <= len(stackIdx) {
			denseIdx = stackIdx[:span]
		} else {
			denseIdx = make([]int32, span)
		}
		for i := range all {
			denseIdx[all[i].ID-minID] = int32(i + 1)
		}
	} else {
		sparseIdx = make(map[cron.EntryID]int, len(all))
		for i := range all {
			sparseIdx[all[i].ID] = i
		}
	}

	type rearmItem struct {
		key string
		id  cron.EntryID
		idx int
	}
	var stackRearm [32]rearmItem
	toRearm := stackRearm[:0]
	if slept && len(entries) > len(stackRearm) {
		toRearm = make([]rearmItem, 0, len(entries))
	}

	var missed []cron.Job
	for key, id := range entries {
		var idx int
		var ok bool
		if denseIdx != nil {
			if id >= minID && id <= maxID {
				if v := denseIdx[id-minID]; v > 0 {
					idx = int(v - 1)
					ok = true
				}
			}
		} else {
			idx, ok = sparseIdx[id]
		}
		if !ok || !all[idx].Valid() {
			continue
		}
		e := &all[idx]
		late := !e.Next.IsZero() && now.Sub(e.Next) > Tick
		if !late && !slept {
			continue
		}
		toRearm = append(toRearm, rearmItem{key: key, id: id, idx: idx})
		if late {
			missed = append(missed, e.Job)
		}
	}

	// Remove all entries before re-scheduling. When re-arming a batch of entries on a
	// running cron, pause the scheduler loop across the batch so robfig/cron does not
	// allocate a new timer and run O(N log N) sort on every individual Remove/Schedule.
	wasRunning := false
	for i := range all {
		if !all[i].Next.IsZero() {
			wasRunning = true
			break
		}
	}
	pauseBatch := wasRunning && len(toRearm) >= 8
	if pauseBatch {
		c.Stop()
	}
	for i := range toRearm {
		c.Remove(toRearm[i].id)
	}
	for i := range toRearm {
		r := &toRearm[i]
		e := &all[r.idx]
		entries[r.key] = c.Schedule(e.Schedule, e.Job)
	}
	if pauseBatch {
		c.Start()
	}
	return missed
}
