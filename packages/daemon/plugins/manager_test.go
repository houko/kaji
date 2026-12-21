//go:build !js

package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
)

func TestExternalPluginExecutableHooksAndCommands(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr := NewManager(st)
	mgr.Configure(t.TempDir(), nil)
	mgr.SetGlobalEnabled(true)
	pluginDir := t.TempDir()
	hooksDir := filepath.Join(pluginDir, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write a real shell hook script that reads JSON payload and writes a marker into the worktree.
	hookScript := filepath.Join(hooksDir, "onWorktreeCreate.sh")
	hookBody := "#!/bin/sh\necho \"hook-ok:$KAJI_PLUGIN_ID:$KAJI_HOOK\"\ntouch \"$KAJI_CWD/.plugin-hook-ran\"\n"
	if err := os.WriteFile(hookScript, []byte(hookBody), 0o755); err != nil {
		t.Fatal(err)
	}

	// Write a real slash command script.
	cmdScript := filepath.Join(pluginDir, "lint-check.sh")
	cmdBody := "#!/bin/sh\necho \"lint-report args=$KAJI_ARGS\"\n"
	if err := os.WriteFile(cmdScript, []byte(cmdBody), 0o755); err != nil {
		t.Fatal(err)
	}

	manifest := `id: custom-dev-helper
name: Custom Dev Helper
version: 1.0.0
description: Real executable hook and slash command test plugin
hooks:
  onWorktreeCreate: hooks/onWorktreeCreate.sh
commands:
  - name: lint-check
    description: Run custom lint script
    exec: lint-check.sh
  - name: bad-escape
    description: Must be rejected by path confinement
    exec: ../../etc/passwd
`
	if err := os.WriteFile(filepath.Join(pluginDir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	installed, err := mgr.InstallFromDirectory(pluginDir)
	if err != nil {
		t.Fatalf("install plugin: %v", err)
	}
	if installed.ID != "custom-dev-helper" {
		t.Fatalf("unexpected plugin id: %q", installed.ID)
	}

	// 1. Run lifecycle hook and verify real execution & side effect in worktree dir.
	wtDir := t.TempDir()
	hookRes := mgr.RunHook(context.Background(), "onWorktreeCreate", wtDir, map[string]any{"branch": "feat/demo"})
	if len(hookRes) != 1 || hookRes[0].ExitCode != 0 || !strings.Contains(hookRes[0].Stdout, "hook-ok:custom-dev-helper:onWorktreeCreate") {
		t.Fatalf("unexpected hook results: %+v", hookRes)
	}
	if _, err := os.Stat(filepath.Join(wtDir, ".plugin-hook-ran")); err != nil {
		t.Fatalf("expected hook marker file in worktree: %v", err)
	}

	// 2. Execute custom slash command.
	cmdRes, err := mgr.ExecuteCommand(context.Background(), "/lint-check", "--strict", wtDir)
	if err != nil {
		t.Fatalf("execute plugin command: %v", err)
	}
	if cmdRes.ExitCode != 0 || cmdRes.Stdout != "lint-report args=--strict" || cmdRes.Prompt != "lint-report args=--strict" {
		t.Fatalf("unexpected command result: %+v", cmdRes)
	}

	// 3. Ensure path traversal is blocked.
	if _, err := mgr.ExecuteCommand(context.Background(), "bad-escape", "", wtDir); err == nil || !strings.Contains(err.Error(), "escapes plugin root") {
		t.Fatalf("expected path traversal rejection, got err=%v", err)
	}
}
