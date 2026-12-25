//go:build !js

package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
)

func setupBenchPlugins(b *testing.B) *Manager {
	b.Helper()
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	mgr := NewManager(st)
	mgr.Configure(b.TempDir(), nil)
	mgr.InitGlobalEnabled(true)
	mgr.SeedBuiltins()

	for i := 0; i < 6; i++ {
		dir := b.TempDir()
		if i%2 == 0 {
			hooksDir := filepath.Join(dir, "hooks")
			if err := os.MkdirAll(hooksDir, 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(hooksDir, "session.turn.before.sh"), []byte("#!/bin/sh\necho '{}'\n"), 0o755); err != nil {
				b.Fatal(err)
			}
		}
		manifest := fmt.Sprintf(`id: bench-plugin-%02d
name: Bench Plugin %02d
version: 1.0.0
description: Benchmark plugin %d
commands:
  - name: bench-cmd-%02d
    description: Benchmark command %d
    template: "run {{args}}"
`, i, i, i, i, i)
		if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
			b.Fatal(err)
		}
		if _, err := mgr.InstallFromDirectory(dir); err != nil {
			b.Fatal(err)
		}
	}
	return mgr
}

func BenchmarkManagerList(b *testing.B) {
	mgr := setupBenchPlugins(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		list, err := mgr.List()
		if err != nil || len(list) == 0 {
			b.Fatalf("list=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkParticipantsLookup(b *testing.B) {
	mgr := setupBenchPlugins(b)
	b.Run("no_matches_hot_hook", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			parts := mgr.participants(HookToolPermissionBefore)
			if len(parts) != 0 {
				b.Fatalf("unexpected parts: %d", len(parts))
			}
		}
	})
	b.Run("matching_script_hooks", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			parts := mgr.participants(HookSessionTurnBefore)
			if len(parts) != 3 {
				b.Fatalf("expected 3 parts, got %d", len(parts))
			}
		}
	})
}

func BenchmarkIsBuiltinID(b *testing.B) {
	ids := []string{"worktree-include", "claude-usage-source", "custom-plugin-xyz"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = isBuiltinID(ids[i%len(ids)])
	}
}

func BenchmarkSlashCommands(b *testing.B) {
	mgr := setupBenchPlugins(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cmds := mgr.SlashCommands()
		if len(cmds) != 6 {
			b.Fatalf("expected 6 commands, got %d", len(cmds))
		}
	}
}

func TestPluginHookDirCacheFreshness(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr := NewManager(st)
	mgr.Configure(t.TempDir(), nil)
	mgr.InitGlobalEnabled(true)

	dir := t.TempDir()
	manifest := "id: hook-fresh\nname: Hook Fresh\nversion: 1.0.0\n"
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if parts := mgr.participants(HookSessionTurnBefore); len(parts) != 0 {
		t.Fatalf("expected 0 participants initially, got %d", len(parts))
	}

	hooksDir := filepath.Join(dir, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(hooksDir, HookSessionTurnBefore+".sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho '{}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if parts := mgr.participants(HookSessionTurnBefore); len(parts) != 1 {
		t.Fatalf("expected 1 participant after adding script, got %d", len(parts))
	}
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if parts := mgr.participants(HookSessionTurnBefore); len(parts) != 0 {
		t.Fatalf("expected 0 participants after removing script, got %d", len(parts))
	}
}
