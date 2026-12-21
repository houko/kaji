package state

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMergeLoadedWorkflowRuns(t *testing.T) {
	gate := &protocol.WorkflowGateState{}
	loaded := []protocol.WorkflowRun{{ID: "waiting", Status: "running"}, {ID: "old", Status: "completed"}}
	current := []protocol.WorkflowRun{
		{ID: "started", Status: "running"},
		{ID: "waiting", Status: "waiting_gate", PendingGate: gate},
		{ID: "old", Status: "running"},
	}
	got := mergeLoadedWorkflowRuns(loaded, current, map[string]bool{"started": true, "waiting": true})
	want := []protocol.WorkflowRun{
		{ID: "started", Status: "running"},
		{ID: "waiting", Status: "waiting_gate", PendingGate: gate},
		{ID: "old", Status: "completed"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged = %+v, want %+v", got, want)
	}
	if got := mergeLoadedWorkflowRuns(loaded, current, nil); !reflect.DeepEqual(got, loaded) {
		t.Fatalf("with nothing newer the loaded list stands: %+v", got)
	}
}
