//go:build !js

package server_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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

// A workflow checks a pull request out as `kaji pr checkout` does: code from outside the repository gets no local files and runs nothing until it is trusted.
func TestWorkflowPullRequestCheckoutIsNotSetUp(t *testing.T) {
	cl, repo := arenaDaemon(t)
	origin := filepath.Join(filepath.Dir(repo), "origin.git")
	lifecycleGit(t, filepath.Dir(repo), "init", "-q", "--bare", "-b", "main", origin)
	lifecycleGit(t, repo, "remote", "add", "origin", origin)
	for name, content := range map[string]string{".gitignore": ".env\n", ".worktreeinclude": ".env\n", ".env": "TOKEN=secret\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lifecycleGit(t, repo, "add", "-A")
	lifecycleGit(t, repo, "commit", "-q", "-m", "Share .env")
	lifecycleGit(t, repo, "push", "-q", "origin", "main")
	lifecycleGit(t, repo, "switch", "-q", "-c", "work")
	commitFile(t, repo, "fork.txt")
	lifecycleGit(t, repo, "push", "-q", "origin", "work:refs/pull/9/head")
	lifecycleGit(t, repo, "switch", "-q", "main")

	for _, c := range []struct {
		target, branch, file string
		setUp                bool
	}{
		{"mode: checkout-pr\n        pr_number: \"#9\"", "kaji-pr-9", "fork.txt", false},
		{"mode: branch-off\n        new_branch: feat/own\n        base: main", "feat/own", ".gitignore", true},
	} {
		wf, err := cl.SaveWorkflow(t.Context(), protocol.WorkflowSpec{Cwd: repo, YAMLSource: `
id: on-` + strings.ReplaceAll(c.branch, "/", "-") + `
initial: look
states:
  look:
    provider: demo
    prompt: "hello"
    target:
      worktree:
        ` + c.target + `
    on:
      "*": done
`})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cl.RunWorkflow(t.Context(), wf.ID, repo, nil); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			runs, err := cl.ListWorkflowRuns(t.Context(), wf.ID, 1)
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) == 1 && runs[0].Status == "completed" {
				break
			}
			if len(runs) == 1 && runs[0].FinishedAt != nil || time.Now().After(deadline) {
				t.Fatalf("runs = %+v", runs)
			}
		}
		list, err := cl.ListWorktrees(t.Context(), repo)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list, func(w protocol.WorktreeEntry) bool { return w.Branch == c.branch })
		if i < 0 {
			t.Fatalf("no worktree on %s: %+v", c.branch, list)
		}
		dir := list[i].Path
		if _, err := os.Stat(filepath.Join(dir, c.file)); err != nil {
			t.Fatalf("%s is not checked out: %v", c.branch, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".env")); (err == nil) != c.setUp {
			t.Fatalf("local files in the worktree on %s: %v", c.branch, err)
		}
		if _, err := cl.StartScript(t.Context(), "", dir, "dev"); (err != nil && strings.Contains(err.Error(), "blocked for PR #9")) == c.setUp {
			t.Fatalf("starting a script on %s: %v", c.branch, err)
		}
	}
}
