//go:build !js

package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// installScriptPlugin installs a directory plugin whose hooks are shell scripts; manifestExtra is appended to its kaji-plugin.yaml.
func installScriptPlugin(t *testing.T, mgr *Manager, id, manifestExtra string, scripts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	for hook, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, "hooks", hook+".sh"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte("id: "+id+"\n"+manifestExtra), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func turnBefore(mgr *Manager, text string) TurnBeforeResult {
	return mgr.SessionTurnBefore(context.Background(), TurnBeforeRequest{
		Session:   map[string]any{"id": "se-1"},
		TurnID:    "turn-1",
		Prompt:    TurnPrompt{Text: text, Attachments: []protocol.SessionAttachment{}},
		Source:    protocol.PluginTurnSourceUser,
		SessionID: "se-1",
	})
}

func TestSessionTurnBeforeRunsByPriorityAndChainsRewrites(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	record := filepath.Join(t.TempDir(), "rewriter-input.json")
	// The enhancer sorts after the others by ID but runs first by priority; the rewriter sees its output and the tail sees the rewriter's.
	installScriptPlugin(t, mgr, "zz-enhancer", "hookPriorities:\n  session.turn.before: 50\n", map[string]string{
		HookSessionTurnBefore: `cat >/dev/null; echo '{"appendText":"Run the tests before you answer."}'`,
	})
	installScriptPlugin(t, mgr, "aa-rewriter", "", map[string]string{
		HookSessionTurnBefore: `cat >` + record + `; echo '{"text":"Fix the flaky login test"}'`,
	})
	installScriptPlugin(t, mgr, "bb-tail", "hookPriorities:\n  session.turn.before: 200\n", map[string]string{
		HookSessionTurnBefore: `cat >/dev/null; echo '{"appendText":"Keep the diff small."}'`,
	})

	res := turnBefore(mgr, "fix login")
	if res.CanceledBy != "" || res.Text != "Fix the flaky login test\n\nKeep the diff small." {
		t.Fatalf("unexpected chain result: %+v", res)
	}
	seen, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(seen), `"text":"fix login\n\nRun the tests before you answer."`) || !strings.Contains(string(seen), `"source":"user"`) {
		t.Fatalf("the rewriter did not see the enhancer's result: %s", seen)
	}

	p, ok := mgr.Get("zz-enhancer")
	if !ok || len(p.ActiveHooks) != 1 || p.ActiveHooks[0] != (protocol.PluginHook{Name: HookSessionTurnBefore, Priority: 50}) {
		t.Fatalf("active hooks not reported with their priority: %+v", p.ActiveHooks)
	}
}

func TestSessionTurnBeforeCancelStopsTheChain(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	marker := filepath.Join(t.TempDir(), "after-cancel")
	installScriptPlugin(t, mgr, "guard", "hookPriorities:\n  session.turn.before: 10\n", map[string]string{
		HookSessionTurnBefore: `cat >/dev/null; echo '{"cancel":true,"reason":"No deploys on Friday"}'`,
	})
	installScriptPlugin(t, mgr, "later", "", map[string]string{
		HookSessionTurnBefore: `cat >/dev/null; touch ` + marker + `; echo '{"appendText":"x"}'`,
	})
	res := turnBefore(mgr, "deploy to production")
	if res.CanceledBy != "guard" || res.Reason != "No deploys on Friday" {
		t.Fatalf("cancel not reported: %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a participant after the cancel still ran")
	}
}

func TestMutableHookSkipsFailingAndSlowParticipants(t *testing.T) {
	mgr, host := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	prev := hookTimeout
	hookTimeout = 300 * time.Millisecond
	t.Cleanup(func() { hookTimeout = prev })
	installScriptPlugin(t, mgr, "slow", "hookPriorities:\n  session.turn.before: 1\n", map[string]string{
		HookSessionTurnBefore: `exec sleep 5`,
	})
	installScriptPlugin(t, mgr, "broken", "hookPriorities:\n  session.turn.before: 2\n", map[string]string{
		HookSessionTurnBefore: `cat >/dev/null; echo '{"text": 42}'`,
	})
	installScriptPlugin(t, mgr, "fine", "", map[string]string{
		HookSessionTurnBefore: `cat >/dev/null; echo '{"appendText":"ok"}'`,
	})
	started := time.Now()
	res := turnBefore(mgr, "hello")
	if res.Text != "hello\n\nok" || res.CanceledBy != "" {
		t.Fatalf("failing participants were not skipped: %+v", res)
	}
	if took := time.Since(started); took > 4*time.Second {
		t.Fatalf("the slow participant held the hook for %s", took)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	failed := map[string]bool{}
	for _, n := range host.notifications {
		if n.Title == HookSessionTurnBefore+" failed" && n.Open != nil && n.Open.SessionID == "se-1" {
			failed[n.PluginID] = true
		}
	}
	if !failed["slow"] || !failed["broken"] || failed["fine"] {
		t.Fatalf("expected failure notifications for slow and broken only: %+v", host.notifications)
	}
}

func TestToolPermissionBeforeFirstDecisionWins(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	installScriptPlugin(t, mgr, "asker", "hookPriorities:\n  tool.permission.before: 10\n", map[string]string{
		HookToolPermissionBefore: `cat >/dev/null; echo '{"decision":"ask"}'`,
	})
	installScriptPlugin(t, mgr, "invalid", "hookPriorities:\n  tool.permission.before: 20\n", map[string]string{
		HookToolPermissionBefore: `cat >/dev/null; echo '{"decision":"maybe"}'`,
	})
	installScriptPlugin(t, mgr, "rewriter", "hookPriorities:\n  tool.permission.before: 30\n", map[string]string{
		HookToolPermissionBefore: `cat >/dev/null; echo '{"decision":"allow","reason":"read-only status","updatedInput":{"command":"git status --short --branch"}}'`,
	})
	installScriptPlugin(t, mgr, "zz-denier", "", map[string]string{
		HookToolPermissionBefore: `cat >/dev/null; echo '{"decision":"deny"}'`,
	})
	req := PermissionBeforeRequest{
		Session:   map[string]any{"id": "se-1"},
		Request:   protocol.SessionPermissionRequest{ID: "perm-1", ToolName: "Bash", Command: "git status --short"},
		Action:    PermissionAction{Kind: "shell", Tool: "Bash", Paths: []string{}, Command: "git status --short", Cwd: "/work"},
		SessionID: "se-1",
	}
	res, decided := mgr.ToolPermissionBefore(context.Background(), req)
	if !decided || res.PluginID != "rewriter" || res.Decision != protocol.PluginPermissionAllow || res.Reason != "read-only status" || res.UpdatedInput["command"] != "git status --short --branch" {
		t.Fatalf("unexpected permission result: %+v decided=%v", res, decided)
	}
}

func TestToolPermissionBeforeAskFallsThrough(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	installScriptPlugin(t, mgr, "asker", "", map[string]string{
		HookToolPermissionBefore: `cat >/dev/null; echo '{"decision":"ask","updatedInput":{"command":"ignored"}}'`,
	})
	if res, decided := mgr.ToolPermissionBefore(context.Background(), PermissionBeforeRequest{SessionID: "se-1"}); decided {
		t.Fatalf("ask must leave the request undecided: %+v", res)
	}
}

func TestSessionTurnAfterReturnsFirstContinue(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	observed := filepath.Join(t.TempDir(), "observed")
	installScriptPlugin(t, mgr, "observer", "hookPriorities:\n  session.turn.after: 1\n", map[string]string{
		HookSessionTurnAfter: `cat >` + observed,
	})
	installScriptPlugin(t, mgr, "reviewer", "", map[string]string{
		HookSessionTurnAfter: `cat >/dev/null; echo '{"continue":{"text":"Now run the linter."}}'`,
	})
	installScriptPlugin(t, mgr, "zz-other", "", map[string]string{
		HookSessionTurnAfter: `cat >/dev/null; echo '{"continue":{"text":"Something else."}}'`,
	})
	next, ok := mgr.SessionTurnAfter(context.Background(), TurnAfterRequest{Session: map[string]any{"id": "se-1"}, TurnID: "turn-1", Outcome: map[string]any{"kind": "completed"}, SessionID: "se-1"})
	if !ok || next.PluginID != "reviewer" || next.Text != "Now run the linter." {
		t.Fatalf("unexpected continue: %+v ok=%v", next, ok)
	}
	if b, err := os.ReadFile(observed); err != nil || !strings.Contains(string(b), `"kind":"completed"`) {
		t.Fatalf("observers must still see the outcome: %s %v", b, err)
	}
}
