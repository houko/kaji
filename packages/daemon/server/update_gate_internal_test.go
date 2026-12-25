//go:build !js

package server

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPrepareRestartWaitBounds(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		deadline time.Time
		want     time.Duration
	}{
		{time.Time{}, protocol.DefaultPrepareRestartWait},
		{now.Add(-time.Minute), 0},
		{now.Add(45 * time.Second), 45 * time.Second},
		{now.Add(time.Hour), protocol.MaxPrepareRestartWait},
	}
	for _, c := range cases {
		if got := prepareRestartWait(c.deadline, now); got != c.want {
			t.Errorf("prepareRestartWait(%v) = %v, want %v", c.deadline, got, c.want)
		}
	}
}

func TestBusyReasonsNameEachKindOfWork(t *testing.T) {
	got := busyReasons(protocol.DaemonBusy{RunningTurns: 2, RunningSchedules: 1, RunningWorkflows: 3, ActiveMoves: 1, Terminals: 4})
	want := []string{"2 running session turns", "1 schedule run", "3 workflow runs", "1 session move"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("busyReasons = %v, want %v", got, want)
	}
	if got := busyReasons(protocol.DaemonBusy{Terminals: 3}); len(got) != 0 {
		t.Fatalf("terminals alone are busy: %v", got)
	}
}

func TestDaemonBusyCountsWorkflowRunsAndMoves(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.trackWorkflowRun(protocol.WorkflowRun{ID: "wr-1", Name: "Release", Status: "running"})
	d.trackWorkflowRun(protocol.WorkflowRun{ID: "wr-2", Name: "Review", Status: "waiting_gate"})
	d.moves.mu.Lock()
	d.moves.jobs = map[string]*moveJob{
		"mv-1": {snap: protocol.SessionMoveSnapshot{ID: "mv-1", SessionTitle: "Fix login", Phase: protocol.SessionMoveSending}},
	}
	d.moves.mu.Unlock()
	b := d.daemonBusy()
	if !b.Busy || b.RunningWorkflows != 1 || b.ActiveMoves != 1 || b.RunningTurns != 0 {
		t.Fatalf("busy = %+v", b)
	}
	want := []protocol.DaemonBusyWork{
		{Kind: protocol.BusyWorkWorkflow, ID: "wr-1", Title: "Release"},
		{Kind: protocol.BusyWorkMove, ID: "mv-1", Title: "Fix login"},
	}
	if !reflect.DeepEqual(b.Work, want) {
		t.Fatalf("work = %+v, want %+v", b.Work, want)
	}
	d.trackWorkflowRun(protocol.WorkflowRun{ID: "wr-1", Name: "Release", Status: "completed"})
	d.moves.mu.Lock()
	d.moves.jobs = nil
	d.moves.mu.Unlock()
	if b := d.daemonBusy(); b.Busy {
		t.Fatalf("busy after the work finished = %+v", b)
	}
	// A hold refuses new moves.
	d.holdForRestart()
	defer d.releaseRestartHold("test")
	if _, err := d.startSessionMove(protocol.SessionMoveRequest{SessionID: "missing"}); err != errRestartHold {
		t.Fatalf("move during the hold: %v", err)
	}
}

func TestUpdateGateBusyReasonsIncludesKilnAndOAuth(t *testing.T) {
	got := busyReasons(protocol.DaemonBusy{KilnJobs: 2, OAuthFlows: 1})
	want := []string{"2 kiln jobs", "1 OAuth flow"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("busyReasons = %v, want %v", got, want)
	}
	got = busyReasons(protocol.DaemonBusy{KilnJobs: 1, OAuthFlows: 2})
	want = []string{"1 kiln job", "2 OAuth flows"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("busyReasons = %v, want %v", got, want)
	}
}
