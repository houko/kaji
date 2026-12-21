//go:build !js

package workflows

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A cron-triggered workflow whose fire passed while the host slept runs once on wake.
func TestCronTriggerMissedDuringSleepRunsOnce(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	updates := make(chan protocol.WorkflowRun, 64)
	eng := NewEngine(st, nil, func(run protocol.WorkflowRun) { updates <- run })
	defer eng.Close()
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: nightly
name: Nightly
trigger: "cron:0 3 * * *"
steps:
  - id: hello
    name: Hello
    kind: shell
    command: "echo hi"
`})
	if err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	next := eng.cron.Entry(eng.cronJobs[wf.ID]).Next
	eng.mu.Unlock()

	eng.reconcileCron(next.Add(-time.Minute), true)
	eng.reconcileCron(next.Add(5*time.Hour), true)
	runIDs := map[string]bool{}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case run := <-updates:
			runIDs[run.ID] = true
			if run.Status != "completed" {
				continue
			}
		case <-deadline:
			t.Fatalf("the missed trigger did not run the workflow (runs seen: %d)", len(runIDs))
		}
		break
	}
	time.Sleep(200 * time.Millisecond)
	for len(updates) > 0 {
		runIDs[(<-updates).ID] = true
	}
	if len(runIDs) != 1 {
		t.Fatalf("missed fires replayed: %d runs", len(runIDs))
	}
}
