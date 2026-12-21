//go:build !js

package workflows

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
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

func TestWorkflowGatePersistenceSurvivesEngineRestart(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	updates1 := make(chan protocol.WorkflowRun, 16)
	eng1 := NewEngine(st, nil, func(r protocol.WorkflowRun) {
		select {
		case updates1 <- r:
		default:
		}
	})

	wf, err := eng1.Save(protocol.WorkflowSpec{
		Name: "Restartable Gate",
		Steps: []protocol.WorkflowStep{
			{ID: "build", Name: "Build", Kind: "shell", Command: "printf 'artifact-42'"},
			{ID: "gate", Name: "Ship?", Kind: "gate", Prompt: "Ship {{steps.build.output}}?", Choices: protocol.GateChoices{{ID: "Approve", Label: "Approve"}, {ID: "Reject", Label: "Reject"}}},
			{ID: "ship", Name: "Ship", Kind: "shell", Command: "printf 'shipped-{{steps.build.output}}-{{steps.gate.output}}'"},
		},
	})
	if err != nil {
		t.Fatalf("save workflow: %v", err)
	}

	run, err := eng1.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("run workflow: %v", err)
	}

	// Wait for waiting_gate, then gracefully shut down Engine 1 (simulating daemon restart).
	deadline := time.After(5 * time.Second)
	for {
		select {
		case u := <-updates1:
			if u.ID == run.ID && u.Status == "waiting_gate" {
				eng1.Close()
				goto restarted
			}
		case <-deadline:
			t.Fatal("timed out waiting for gate before restart")
		}
	}

restarted:
	time.Sleep(80 * time.Millisecond)

	// Start fresh Engine 2 on the same SQLite store; RecoverWaitingGates must re-arm the gate.
	updates2 := make(chan protocol.WorkflowRun, 16)
	eng2 := NewEngine(st, nil, func(r protocol.WorkflowRun) {
		select {
		case updates2 <- r:
		default:
		}
	})
	defer eng2.Close()

	// Wait briefly for recovery goroutine to register the gate channel.
	var resolveErr error
	for i := 0; i < 40; i++ {
		resolveErr = eng2.ResolveGate(run.ID, "Approve")
		if resolveErr == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if resolveErr != nil {
		t.Fatalf("ResolveGate after engine restart failed: %v", resolveErr)
	}

	deadline = time.After(5 * time.Second)
	for {
		select {
		case u := <-updates2:
			if u.ID == run.ID && u.Status == "completed" {
				if len(u.Steps) != 3 || u.Steps[2].Output != "shipped-artifact-42-Approve" {
					t.Fatalf("unexpected resumed workflow output: %+v", u.Steps)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for resumed workflow completion")
		}
	}
}
