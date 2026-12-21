//go:build !js

package server_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBundledSkillsInstallerRPCs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	snap, err := cl.AgentSkillsStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateNotInstalled || len(snap.Catalog) < 6 || len(snap.InstallDirs) != 3 {
		t.Fatalf("initial status = %+v", snap)
	}

	snap, err = cl.SaveAgentSkillSelection(ctx, protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateUpToDate {
		t.Fatalf("after install = %+v", snap)
	}
	for _, root := range []string{".agents/skills", ".claude/skills", ".gemini/config/skills"} {
		if _, err := os.Stat(filepath.Join(home, root, "kaji-handoff", "SKILL.md")); err != nil {
			t.Fatalf("%s: %v", root, err)
		}
	}

	custom := protocol.AgentSkillSelection{Mode: protocol.SkillSelectionCustom, Skills: []string{"kaji"}}
	snap, err = cl.SaveAgentSkillSelection(ctx, custom, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snap.ConfirmationRequired == nil || len(snap.ConfirmationRequired.Removals) != 5 {
		t.Fatalf("confirmation = %+v", snap.ConfirmationRequired)
	}
	snap, err = cl.SaveAgentSkillSelection(ctx, custom, snap.ConfirmationRequired.Removals)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Installed) != 1 || snap.Installed[0] != "kaji" {
		t.Fatalf("installed = %v", snap.Installed)
	}

	snap, err = cl.UninstallAgentSkills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateNotInstalled || snap.Selection.Mode != protocol.SkillSelectionCustom {
		t.Fatalf("after uninstall = %+v", snap)
	}
	snap, err = cl.ReconcileAgentSkills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Installed) != 1 || snap.State != protocol.SkillsStateUpToDate {
		t.Fatalf("after reconcile = %+v", snap)
	}
}

func TestWorkflowGateNoteAndHookActivityTrigger(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: `
id: on-stop
trigger: hook:Stop
initial: review
states:
  review:
    kind: gate
    title: "Review ${{ event.provider }} turn"
    choices: [accept, redo]
    on:
      accept:
        terminal: done
        outputs:
          note: "${{ gate.note }}"
      redo: failed
`, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	// Provider hooks reach the daemon through `kaji hooks <provider> <event>`, which posts here.
	url := "http" + d.WSURL()[len("ws"):len(d.WSURL())-len("/ws")] + "/hooks/activity"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"provider":"claude","event":"Stop","state":"idle"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	var run protocol.WorkflowRun
	deadline := time.Now().Add(10 * time.Second)
	for {
		runs, err := cl.ListWorkflowRuns(ctx, wf.ID, 5)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) == 1 && runs[0].PendingGate != nil {
			run = runs[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("hook did not start a gated run: %+v", runs)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if run.PendingGate.Prompt != "Review claude turn" {
		t.Fatalf("gate prompt = %q", run.PendingGate.Prompt)
	}
	if err := cl.ResolveWorkflowGateWithNote(ctx, run.ID, "bogus", "", ""); err == nil {
		t.Fatal("undeclared choice accepted over RPC")
	}
	if err := cl.ResolveWorkflowGateWithNote(ctx, run.ID, "accept", "ship it", "tester"); err != nil {
		t.Fatal(err)
	}
	for {
		runs, err := cl.ListWorkflowRuns(ctx, wf.ID, 5)
		if err != nil {
			t.Fatal(err)
		}
		if runs[0].Status == "completed" {
			if runs[0].Outputs["note"] != "ship it" || runs[0].Gate == nil || runs[0].Gate.Actor != "tester" {
				t.Fatalf("completed run = %+v", runs[0])
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not complete: %+v", runs[0])
		}
		time.Sleep(50 * time.Millisecond)
	}
}
