//go:build !js

package fixture

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WaitScheduleRun polls the daemon until the schedule's newest run is no longer running.
func WaitScheduleRun(t *testing.T, cl *client.Client, scheduleID string, count int) protocol.ScheduleRun {
	t.Helper()
	var lastRuns []protocol.ScheduleRun
	var settled protocol.ScheduleRun
	ok := Poll(20*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		runs, err := cl.ScheduleRuns(ctx, scheduleID, 10)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		lastRuns = runs
		if len(runs) >= count && runs[0].Status != protocol.ScheduleRunRunning {
			settled = runs[0]
			return true
		}
		return false
	})
	if !ok {
		t.Fatalf("schedule %s did not settle run %d: %+v", scheduleID, count, lastRuns)
	}
	return settled
}
