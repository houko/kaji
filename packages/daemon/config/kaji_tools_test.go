//go:build !js

package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A config written before the workspace and pull_requests groups were split out of orchestration keeps those tools off after upgrade, and the migration runs only once.
func TestLegacyOrchestrationDisableMigratesOnce(t *testing.T) {
	home := t.TempDir()
	legacy := "disabled_kaji_tool_groups:\n  - orchestration\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := mgr.Config()
	for _, g := range []string{protocol.KajiToolGroupOrchestration, protocol.KajiToolGroupWorkspace, protocol.KajiToolGroupPullRequests} {
		if cfg.KajiToolGroupEnabled(g) {
			t.Fatalf("legacy config left group %q enabled: %v", g, cfg.DisabledKajiToolGroups)
		}
	}
	if cfg.KajiToolGroupsVersion != protocol.KajiToolGroupsLayoutVersion {
		t.Fatalf("migration did not stamp the layout version: %d", cfg.KajiToolGroupsVersion)
	}
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "kaji_tool_groups_version: 1") || !strings.Contains(string(raw), "- workspace") {
		t.Fatalf("migration was not persisted:\n%s", raw)
	}

	// The user deliberately re-enables workspace through a client that replaces the whole config (and never carries the daemon-owned marker); it must stay enabled across reloads and restarts.
	next := mgr.Config()
	next.KajiToolGroupsVersion = 0
	next.DisabledKajiToolGroups = slices.DeleteFunc(slices.Clone(next.DisabledKajiToolGroups), func(g string) bool { return g == protocol.KajiToolGroupWorkspace })
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) { *c = next }); err != nil {
		t.Fatal(err)
	}
	if cfg, err := mgr.Reload(); err != nil || !cfg.KajiToolGroupEnabled(protocol.KajiToolGroupWorkspace) || cfg.KajiToolGroupEnabled(protocol.KajiToolGroupOrchestration) {
		t.Fatalf("reload re-applied the migration: %v, %v", cfg.DisabledKajiToolGroups, err)
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := reopened.Config(); !cfg.KajiToolGroupEnabled(protocol.KajiToolGroupWorkspace) || cfg.KajiToolGroupEnabled(protocol.KajiToolGroupOrchestration) {
		t.Fatalf("restart re-applied the migration: %v", cfg.DisabledKajiToolGroups)
	}
}

// A legacy config that kept orchestration on gains no disabled groups, and a fresh config starts at the current layout.
func TestKajiToolGroupsMigrationLeavesOtherConfigs(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("disabled_kaji_tool_groups:\n  - browser\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config().DisabledKajiToolGroups; !slices.Equal(got, []string{protocol.KajiToolGroupBrowser}) {
		t.Fatalf("disabled groups = %v, want [browser]", got)
	}

	fresh, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.Config().KajiToolGroupsVersion; got != protocol.KajiToolGroupsLayoutVersion {
		t.Fatalf("fresh config layout version = %d", got)
	}
}

func TestKajiToolsModeValidation(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetConfigValue("providers.claude.kaji_tools.mode", "Deferred"); err != nil {
		t.Fatalf("case-insensitive mode rejected: %v", err)
	}
	if !mgr.Config().KajiToolsPolicyFor("claude").Deferred() {
		t.Fatal("mode Deferred did not defer tool groups")
	}
	if _, err := mgr.SetConfigValue("providers.claude.kaji_tools.mode", "defered"); err == nil || !strings.Contains(err.Error(), "kaji_tools.mode") {
		t.Fatalf("misspelled mode accepted or unclear error: %v", err)
	}
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.Providers = map[string]protocol.ProviderUserConf{"codex": {KajiTools: &protocol.KajiToolsPolicy{Mode: "lazy"}}}
	}); err == nil {
		t.Fatal("UpdateConfig accepted an unknown kaji_tools mode")
	}

	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "config.yaml"), []byte("providers:\n  claude:\n    kaji_tools:\n      mode: lazy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bad); err == nil || !strings.Contains(err.Error(), "providers.claude.kaji_tools.mode") {
		t.Fatalf("loading an unknown kaji_tools mode: %v", err)
	}
}
