//go:build !js

package schedule

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A scheduled run whose turn stops at the account usage limit waits for the continuation instead of failing, and fails only once the continuation is canceled.
func TestRunWaitsForUsageLimitReset(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "simulate the usage limit", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, waiting := f.sessions.PendingResume(ag.ID); waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the demo turn never stopped at its usage limit")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if got, _ := f.runner.Get(sc.ID); got.RunCount != 0 {
		t.Fatalf("a run waiting for the reset must not settle: %+v", got)
	}
	if _, err := f.runner.RunOnce(sc.ID); err == nil {
		t.Fatal("the waiting run keeps the schedule busy")
	}

	off := false
	if _, err := f.sessions.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, AutoResume: &off}); err != nil {
		t.Fatal(err)
	}
	got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if got.LastStatus != protocol.ScheduleRunFailed {
		t.Fatalf("a canceled continuation fails the run, got %+v", got)
	}
}
