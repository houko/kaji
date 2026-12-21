//go:build !js

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnStallMinutesSetting(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config().TurnStallMinutes; got != protocol.DefaultTurnStallMinutes {
		t.Fatalf("default turn_stall_minutes = %d, want %d", got, protocol.DefaultTurnStallMinutes)
	}

	// 0 disables the watchdog and survives a reload instead of falling back to the default.
	if _, err := mgr.SetConfigValue("turn_stall_minutes", ParseConfigScalar("0")); err != nil {
		t.Fatal(err)
	}
	if cfg, err := mgr.Reload(); err != nil || cfg.TurnStallMinutes != 0 {
		t.Fatalf("reloaded turn_stall_minutes = %d, %v", cfg.TurnStallMinutes, err)
	}

	for _, bad := range []string{"-1", "1441"} {
		if _, err := mgr.SetConfigValue("turn_stall_minutes", ParseConfigScalar(bad)); err == nil {
			t.Fatalf("accepted turn_stall_minutes %s", bad)
		}
	}
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.TurnStallMinutes = protocol.MaxTurnStallMinutes + 1 }); err == nil {
		t.Fatal("UpdateConfig accepted a limit above the maximum")
	}
	if got := mgr.Config().TurnStallMinutes; got != 0 {
		t.Fatalf("a rejected edit changed turn_stall_minutes to %d", got)
	}

	// A config.yaml written before the setting existed gets the default.
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("listen_addr: 127.0.0.1:6767\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := mgr.Reload(); err != nil || cfg.TurnStallMinutes != protocol.DefaultTurnStallMinutes {
		t.Fatalf("legacy config turn_stall_minutes = %d, %v", cfg.TurnStallMinutes, err)
	}
}
