//go:build !js

package automationcmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestApplyPreRunFlags(t *testing.T) {
	given := func(flags ...string) func(string) bool {
		return func(name string) bool {
			for _, f := range flags {
				if f == name {
					return true
				}
			}
			return false
		}
	}
	var sc protocol.Schedule
	if err := applyPreRunFlags(&sc, given("pre-run-timeout"), "", time.Minute); err == nil {
		t.Fatal("a timeout without a command should fail")
	}
	if err := applyPreRunFlags(&sc, given("pre-run", "pre-run-timeout"), " ./gate.sh ", 90*time.Second); err != nil {
		t.Fatal(err)
	}
	if sc.PreRun == nil || sc.PreRun.Command != "./gate.sh" || sc.PreRun.TimeoutMs != 90000 {
		t.Fatalf("gate %+v", sc.PreRun)
	}
	if err := applyPreRunFlags(&sc, given("pre-run"), "./other.sh", 0); err != nil || sc.PreRun.TimeoutMs != 90000 {
		t.Fatalf("changing the command must keep the timeout: %+v %v", sc.PreRun, err)
	}
	if err := applyPreRunFlags(&sc, given("pre-run"), "", 0); err != nil || sc.PreRun != nil {
		t.Fatalf("an empty --pre-run must remove the gate: %+v %v", sc.PreRun, err)
	}
}

func TestRunStatusLabel(t *testing.T) {
	cases := map[string]protocol.ScheduleRun{
		"completed (quiet)":   {Status: protocol.ScheduleRunCompleted, Silent: true},
		"completed (alerted)": {Status: protocol.ScheduleRunCompleted, Silent: true, Notified: true},
		"failed (transient)":  {Status: protocol.ScheduleRunFailed, Hook: &protocol.ScheduleHookResult{Decision: protocol.ScheduleHookBlock, Transient: true}},
		"skipped":             {Status: protocol.ScheduleRunSkipped},
		"completed":           {Status: protocol.ScheduleRunCompleted},
		"failed (alerted)":    {Status: protocol.ScheduleRunFailed, Notified: true, Hook: &protocol.ScheduleHookResult{Decision: protocol.ScheduleHookBlock}},
	}
	for want, run := range cases {
		if got := runStatusLabel(run); got != want {
			t.Errorf("runStatusLabel(%+v) = %q, want %q", run, got, want)
		}
	}
}
