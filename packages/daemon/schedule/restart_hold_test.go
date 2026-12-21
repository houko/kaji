//go:build !js

package schedule

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRestartHoldDefersDueRunsAndRefusesManualOnes(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "hello", Cwd: t.TempDir(), Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.SetRestartHold(true)
	if _, err := f.runner.RunOnce(sc.ID); err == nil {
		t.Fatal("a manual run started while the daemon prepares to restart")
	}
	f.runner.fire(sc.ID)
	got, err := f.runner.Get(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RunCount != 0 || got.Deferred == nil || got.Deferred.LastReason != protocol.ScheduleDeferDaemonRestart {
		t.Fatalf("due run under the hold: runs %d, deferral %+v", got.RunCount, got.Deferred)
	}
	if rt := f.runner.Runtime(); rt.SlotsInUse != 0 {
		t.Fatalf("a held run took a slot: %+v", rt)
	}

	f.runner.SetRestartHold(false)
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatal(err)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 && s.Deferred == nil })
}
