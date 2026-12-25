package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNodePhase(t *testing.T) {
	ok := nodeReading{status: &protocol.DaemonStatus{}}
	for _, tc := range []struct {
		name     string
		facts    nodeFacts
		reading  nodeReading
		answered bool
		want     NodePhase
		err      string
	}{
		{"answers", nodeFacts{reachable: true}, ok, true, NodeActive, ""},
		{"not asked yet", nodeFacts{reachable: true}, nodeReading{}, false, NodeChecking, ""},
		{"connecting", nodeFacts{connecting: true}, nodeReading{}, false, NodeChecking, ""},
		{"out of reach keeps no old state", nodeFacts{}, ok, true, NodeOffline, ""},
		{"holds new work", nodeFacts{reachable: true}, nodeReading{status: &protocol.DaemonStatus{Draining: true}}, true, NodeDraining, ""},
		{"gone while it updates", nodeFacts{updating: true}, nodeReading{}, false, NodeUpdating, ""},
		{"update failed", nodeFacts{reachable: true, updateFailed: true, updateError: "no space"}, ok, true, NodeFailed, "no space"},
		{"answers with an error", nodeFacts{reachable: true}, nodeReading{err: "refused"}, true, NodeFailed, "refused"},
		{"link gave up", nodeFacts{linkError: "another identity"}, nodeReading{}, false, NodeFailed, "another identity"},
	} {
		if got, err := nodePhase(tc.facts, tc.reading, tc.answered); got != tc.want || err != tc.err {
			t.Errorf("%s: %s %q, want %s %q", tc.name, got, err, tc.want, tc.err)
		}
	}
}

// One slow answer keeps the last reading, several in a row fail the daemon, and the charts keep the newest NodeHistory readings.
func TestNodeReadingFollow(t *testing.T) {
	busy, total, avail := 40.0, uint64(100), uint64(25)
	good := nodeReading{status: &protocol.DaemonStatus{}, machine: &protocol.MachineStatus{CPUBusyPercent: &busy, MemoryTotal: &total, MemoryAvailable: &avail}}
	var r nodeReading
	for range NodeHistory + 5 {
		r = good.follow(r)
	}
	if len(r.cpu) != NodeHistory || len(r.memory) != NodeHistory || r.memory[0] != 75 || len(r.load) != 0 {
		t.Fatalf("history: %d cpu, %d memory, %d load", len(r.cpu), len(r.memory), len(r.load))
	}
	bad := nodeReading{err: "timeout"}
	if r = bad.follow(r); r.err != "" || r.status == nil {
		t.Fatalf("one failure already shows: %+v", r)
	}
	r = bad.follow(bad.follow(r))
	if r.err != "timeout" {
		t.Fatal("three failures in a row do not show")
	}
	if r = good.follow(r); r.err != "" || r.failures != 0 {
		t.Fatal("an answer does not clear the failure")
	}
}
