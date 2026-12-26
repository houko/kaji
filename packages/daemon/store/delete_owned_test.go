//go:build !js

package store

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// idsIn lists the rows of table, which outlive their owner unless they are deleted with it.
func idsIn(t *testing.T, st *Store, table string) []string {
	t.Helper()
	rows, err := st.db.Query(`SELECT id FROM ` + table + ` ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}

// A run that still goes on, or waits at a gate, keeps its record until it ends, since answering the gate reads it.
func TestDeleteWorkflowTakesItsRuns(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"gone", "kept"} {
		if _, err := st.SaveWorkflow(protocol.WorkflowSpec{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
		for _, status := range []string{"queued", "running", "waiting_gate", "completed", "failed", "canceled"} {
			if err := st.SaveWorkflowRun(protocol.WorkflowRun{ID: id + "-" + status, WorkflowID: id, Status: status, StartedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	kept := []string{"kept-canceled", "kept-completed", "kept-failed", "kept-queued", "kept-running", "kept-waiting_gate"}
	if err := st.DeleteWorkflow("gone"); err != nil {
		t.Fatal(err)
	}
	if ids := idsIn(t, st, "workflow_runs"); !slices.Equal(ids, append([]string{"gone-running", "gone-waiting_gate"}, kept...)) {
		t.Fatalf("runs left: %v", ids)
	}
	for _, id := range []string{"gone-running", "gone-waiting_gate"} {
		if err := st.SaveWorkflowRun(protocol.WorkflowRun{ID: id, WorkflowID: "gone", Status: "completed", StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if ids := idsIn(t, st, "workflow_runs"); !slices.Equal(ids, kept) {
		t.Fatalf("runs left after the last ones ended: %v", ids)
	}
}

func TestScheduleRunDoesNotOutliveItsSchedule(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"gone", "kept"} {
		if _, err := st.SaveSchedule(protocol.Schedule{ID: id}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: id, ScheduleID: id, Status: protocol.ScheduleRunRunning}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DeleteSchedule("gone"); err != nil {
		t.Fatal(err)
	}
	// What the runner saves when the run ends.
	for _, id := range []string{"gone", "kept"} {
		if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: id, ScheduleID: id, Status: protocol.ScheduleRunCompleted}); err != nil {
			t.Fatal(err)
		}
	}
	if ids := idsIn(t, st, "schedule_runs"); !slices.Equal(ids, []string{"kept"}) {
		t.Fatalf("runs left: %v", ids)
	}
	if run, ok, err := st.GetScheduleRun("kept"); err != nil || !ok || run.Status != protocol.ScheduleRunCompleted {
		t.Fatalf("the other run = %+v, %v, %v", run, ok, err)
	}
}
