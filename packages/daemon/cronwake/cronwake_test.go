//go:build !js

package cronwake

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

// hourly fires an hour after the time it is asked about, like a cron registered now that next runs in an hour.
type hourly struct{}

func (hourly) Next(t time.Time) time.Time { return t.Add(time.Hour) }

func TestSlept(t *testing.T) {
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if Slept(base, base.Add(Tick)) || Slept(base, base.Add(Tick+SuspendGap)) {
		t.Fatal("an on-time tick counted as sleep")
	}
	if !Slept(base, base.Add(Tick+SuspendGap+time.Second)) {
		t.Fatal("a tick late by more than the suspend gap did not count as sleep")
	}
}

func TestReconcileRunsMissedFireOnceAndRearms(t *testing.T) {
	c := cron.New()
	c.Start()
	defer c.Stop()
	var runs atomic.Int32
	job := cron.FuncJob(func() { runs.Add(1) })
	entries := map[string]cron.EntryID{"a": c.Schedule(hourly{}, job)}
	first := entries["a"]
	next := c.Entry(first).Next

	// On time and awake: nothing changes.
	if missed := Reconcile(c, entries, next.Add(-time.Minute), false); len(missed) != 0 || entries["a"] != first {
		t.Fatalf("missed=%d entry=%v, want no change", len(missed), entries["a"])
	}
	// Awake after a sleep that missed nothing: the entry is re-armed but nothing runs.
	if missed := Reconcile(c, entries, next.Add(-time.Minute), true); len(missed) != 0 || entries["a"] == first {
		t.Fatalf("missed=%d entry=%v, want a re-armed entry and no run", len(missed), entries["a"])
	}
	// Three hours past the fire: three slots were missed but the job runs once, and the next fire is computed afresh.
	rearmed := entries["a"]
	missed := Reconcile(c, entries, next.Add(3*time.Hour), false)
	if len(missed) != 1 {
		t.Fatalf("got %d missed jobs, want 1", len(missed))
	}
	missed[0].Run()
	if runs.Load() != 1 {
		t.Fatalf("job ran %d times, want 1", runs.Load())
	}
	if entries["a"] == rearmed || !c.Entry(entries["a"]).Valid() || c.Entry(rearmed).Valid() {
		t.Fatal("the missed entry was not replaced by a fresh one")
	}
	if got := len(c.Entries()); got != 1 {
		t.Fatalf("cron holds %d entries, want 1", got)
	}
}
