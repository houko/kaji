//go:build !js

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceCleanupSettings(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if r := mgr.Config().WorkspaceCleanupRules(); !r.Merged || r.Inactive.Days != 0 || r.FinishedScheduleRuns || r.FinishedArenaLanes || r.FinishedSwarmWorkers || r.EffectiveKeepWhen() != protocol.KeepWhenAnyLocalFiles {
		t.Fatalf("default cleanup rules = %+v", r)
	}

	// A config written before workspace cleanup existed keeps its auto_archive_on_merge choice as the merged rule.
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("listen_addr: 127.0.0.1:6767\nauto_archive_on_merge: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := mgr.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if r := cfg.WorkspaceCleanupRules(); !r.Merged || r.Inactive.Days != 0 {
		t.Fatalf("legacy merged rule = %+v", r)
	}

	// Nested keys edit the section; the merged rule stays under its old key.
	if _, err := mgr.SetConfigValue("workspace_cleanup.inactive.days", ParseConfigScalar("30")); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetConfigValue("workspace_cleanup.keep_when", ParseConfigScalar("unpushed")); err != nil {
		t.Fatal(err)
	}
	cfg, err = mgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		r := c.WorkspaceCleanupRules()
		r.Merged = false
		r.FinishedArenaLanes = true
		r.FinishedSwarmWorkers = true
		c.SetWorkspaceCleanupRules(r)
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err = mgr.Reload(); err != nil {
		t.Fatal(err)
	}
	r := cfg.WorkspaceCleanupRules()
	if r.Merged || cfg.AutoArchiveMerge || r.Inactive.Days != 30 || !r.FinishedArenaLanes || !r.FinishedSwarmWorkers || r.EffectiveKeepWhen() != protocol.KeepWhenUnpushed || r.InactiveAction() != protocol.CleanupArchive {
		t.Fatalf("reloaded cleanup rules = %+v (auto_archive_on_merge %v)", r, cfg.AutoArchiveMerge)
	}

	// The rule can be set alone by its key, as the CLI does, and then turns cleanup on.
	if cfg, err = mgr.SetConfigValue("workspace_cleanup", map[string]any{"finished_swarm_workers": true}); err != nil {
		t.Fatal(err)
	}
	if r := cfg.WorkspaceCleanupRules(); !r.FinishedSwarmWorkers || r.FinishedArenaLanes || !r.AnyEnabled() {
		t.Fatalf("only the swarm rule = %+v", r)
	}

	for key, bad := range map[string]string{"workspace_cleanup.inactive.days": "-1", "workspace_cleanup.inactive.action": "wipe", "workspace_cleanup.keep_when": "never"} {
		if _, err := mgr.SetConfigValue(key, ParseConfigScalar(bad)); err == nil {
			t.Fatalf("accepted %s = %s", key, bad)
		}
	}
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.WorkspaceCleanup.Inactive.Days = protocol.MaxWorkspaceCleanupDays + 1
	}); err == nil {
		t.Fatal("UpdateConfig accepted inactive days above the maximum")
	}
}

// Every config was saved with the merged rule off, its old default. It is switched on once, and whoever switches it off after that has the last word.
func TestMergedCleanupIsSwitchedOnOnce(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("listen_addr: 127.0.0.1:6767\nauto_archive_on_merge: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if !mgr.Config().AutoArchiveMerge {
		t.Fatal("the rule is still off")
	}
	// A client saves the config as it knows it, without the marker.
	next := mgr.Config()
	next.AutoArchiveMerge, next.MergedCleanupVersion = false, 0
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) { *c = next }); err != nil {
		t.Fatal(err)
	}
	if mgr, err = Open(home); err != nil || mgr.Config().AutoArchiveMerge {
		t.Fatalf("switched on again: %v", err)
	}
}
