//go:build !js

package workflows

import (
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
)

func TestWorkflowGateApproveAndCronRegistration(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	updates := make(chan protocol.WorkflowRun, 16)
	eng := NewEngine(st, nil, func(run protocol.WorkflowRun) {
		select {
		case updates <- run:
		default:
		}
	})
	defer eng.Close()

	yamlSrc := `
id: release-pipeline
name: Release Pipeline
trigger: "cron:0 9 * * *"
steps:
  - id: prep
    name: Prepare
    kind: shell
    command: "echo v1.2.3"
  - id: approval
    name: Human Approval
    kind: gate
    prompt: "Release {{steps.prep.output}}?"
    choices: ["Approve", "Reject"]
  - id: deploy
    name: Deploy
    kind: shell
    command: "echo deployed-{{steps.prep.output}}-{{steps.approval.output}}"
`
	saved, err := eng.Save(protocol.WorkflowSpec{YAMLSource: yamlSrc})
	if err != nil {
		t.Fatalf("Save workflow: %v", err)
	}
	if len(eng.cronJobs) != 1 {
		t.Fatalf("expected 1 cron job registered, got %d", len(eng.cronJobs))
	}

	run, err := eng.Run(saved.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("Run workflow: %v", err)
	}

	// Wait until waiting_gate
	deadline := time.After(5 * time.Second)
	for {
		select {
		case u := <-updates:
			if u.ID == run.ID && u.Status == "waiting_gate" && u.PendingGate != nil {
				if u.PendingGate.Prompt != "Release v1.2.3?" {
					t.Fatalf("unexpected gate prompt: %q", u.PendingGate.Prompt)
				}
				if err := eng.ResolveGate(run.ID, "Approve"); err != nil {
					t.Fatalf("ResolveGate: %v", err)
				}
				goto waitComplete
			}
		case <-deadline:
			t.Fatal("timed out waiting for workflow gate")
		}
	}

waitComplete:
	deadline = time.After(5 * time.Second)
	for {
		select {
		case u := <-updates:
			if u.ID == run.ID && u.Status == "completed" {
				if len(u.Steps) != 3 || u.Steps[2].Output != "deployed-v1.2.3-Approve" {
					t.Fatalf("unexpected final step output: %+v", u.Steps)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for workflow completion")
		}
	}
}
