//go:build !js

package worktree

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadSharedDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("worktree:\n  setup: npm ci\n  sharedDirectories:\n    - node_modules\n    - \" .venv \"\n    - \"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.SharedDirectories, []string{"node_modules", ".venv"}) {
		t.Fatalf("SharedDirectories = %q", cfg.SharedDirectories)
	}
	// Shared directories are not commands: they neither need approval nor change the approved fingerprint.
	without := cfg
	without.SharedDirectories = nil
	if cfg.Hash() != without.Hash() || slices.Contains(cfg.PendingCommands(), "node_modules") {
		t.Fatal("shared directories must stay out of the command approval")
	}

	json := t.TempDir()
	if err := os.WriteFile(filepath.Join(json, "paseo.json"), []byte(`{"worktree":{"sharedDirectories":["packages/web/.next"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(json)
	if err != nil || !slices.Equal(cfg.SharedDirectories, []string{"packages/web/.next"}) || cfg.HasRepoCommands() {
		t.Fatalf("paseo.json sharedDirectories = %+v err=%v", cfg, err)
	}
}
