//go:build !js

package schedule

import (
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRunActivityReportsStartAndSettle(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	var events []string
	f.runner.SetRunActivity(func(runID string, active bool) {
		mu.Lock()
		defer mu.Unlock()
		state := "settled"
		if active {
			state = "started"
		}
		events = append(events, runID+" "+state)
	})
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "hello", Cwd: t.TempDir(), Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	mu.Lock()
	defer mu.Unlock()
	want := []string{run.ID + " started", run.ID + " settled"}
	if len(events) != 2 || events[0] != want[0] || events[1] != want[1] {
		t.Fatalf("run activity = %v, want %v", events, want)
	}
}
