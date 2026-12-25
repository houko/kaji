//go:build !js

package config

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLimitSettings(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := mgr.Config()
	if cfg.TurnMaxMinutes != 0 || cfg.TurnMaxCostUSD != 0 || cfg.SessionMaxCostUSD != 0 || !cfg.ChildSessionDefaultBudget.IsZero() {
		t.Fatalf("limits are on by default: %+v", cfg)
	}
	for key, value := range map[string]string{"turn_max_minutes": "30", "turn_max_cost_usd": "2.5", "session_max_cost_usd": "20", "child_session_default_budget.turns": "10"} {
		if _, err := mgr.SetConfigValue(key, ParseConfigScalar(value)); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	cfg, err = mgr.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TurnMaxMinutes != 30 || cfg.TurnMaxCostUSD != 2.5 || cfg.SessionMaxCostUSD != 20 || cfg.ChildSessionDefaultBudget.Turns != 10 {
		t.Fatalf("reloaded limits = %d %v %v %+v", cfg.TurnMaxMinutes, cfg.TurnMaxCostUSD, cfg.SessionMaxCostUSD, cfg.ChildSessionDefaultBudget)
	}
	for key, bad := range map[string]string{"turn_max_minutes": "1441", "turn_max_cost_usd": "-1", "child_session_default_budget.tokens": "-5"} {
		if _, err := mgr.SetConfigValue(key, ParseConfigScalar(bad)); err == nil {
			t.Fatalf("accepted %s %s", key, bad)
		}
	}
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.SessionMaxCostUSD = -1 }); err == nil {
		t.Fatal("UpdateConfig accepted a negative cost cap")
	}
}
