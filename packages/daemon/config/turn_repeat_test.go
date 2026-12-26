//go:build !js

package config

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnRepeatCallsSetting(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config().TurnRepeatCalls; got != protocol.DefaultTurnRepeatCalls {
		t.Fatalf("default turn_repeat_calls = %d", got)
	}
	for _, bad := range []string{"-1", "1", "2", "1001"} {
		if _, err := mgr.SetConfigValue("turn_repeat_calls", ParseConfigScalar(bad)); err == nil {
			t.Errorf("accepted turn_repeat_calls %s", bad)
		}
	}
	if _, err := mgr.SetConfigValue("turn_repeat_calls", ParseConfigScalar("0")); err != nil {
		t.Fatal(err)
	}
	if cfg, err := mgr.Reload(); err != nil || cfg.TurnRepeatCalls != 0 {
		t.Fatalf("reloaded turn_repeat_calls = %d, %v", cfg.TurnRepeatCalls, err)
	}
}
