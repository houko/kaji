//go:build !js

package config

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnRetriesSetting(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config().TurnRetries; got != protocol.DefaultTurnRetries {
		t.Fatalf("default turn_retries = %d", got)
	}
	for _, bad := range []string{"-1", "11"} {
		if _, err := mgr.SetConfigValue("turn_retries", ParseConfigScalar(bad)); err == nil {
			t.Errorf("accepted turn_retries %s", bad)
		}
	}
	if _, err := mgr.SetConfigValue("turn_retries", ParseConfigScalar("0")); err != nil {
		t.Fatal(err)
	}
	if cfg, err := mgr.Reload(); err != nil || cfg.TurnRetries != 0 {
		t.Fatalf("reloaded turn_retries = %d, %v", cfg.TurnRetries, err)
	}
}
