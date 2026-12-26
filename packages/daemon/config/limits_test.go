//go:build !js

package config

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSwarmSettings(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The limits show before anyone sets them.
	for key, want := range map[string]string{"swarm_max_tasks": "32", "swarm_max_workers": "8", "swarm_max_cost_usd": "10", "swarm_max_minutes": "120"} {
		if v, ok, err := mgr.GetConfigValue(key); err != nil || !ok || fmt.Sprint(v) != want {
			t.Fatalf("%s = %v %v %v, want %s", key, v, ok, err, want)
		}
	}
	for key, values := range map[string][2][]string{"swarm_max_tasks": {{"2", "200", "0"}, {"1", "-1", "201"}}, "swarm_max_workers": {{"1", "64", "0"}, {"-1", "65"}}, "swarm_max_cost_usd": {{"0.5", "1000", "0"}, {"-1", "1000.5"}}, "swarm_max_minutes": {{"1", "1440", "0"}, {"-1", "1441"}}} {
		for _, bad := range values[1] {
			if _, err := mgr.SetConfigValue(key, ParseConfigScalar(bad)); err == nil {
				t.Errorf("accepted %s %s", key, bad)
			}
		}
		for _, good := range values[0] {
			if _, err := mgr.SetConfigValue(key, ParseConfigScalar(good)); err != nil {
				t.Errorf("set %s %s: %v", key, good, err)
			}
		}
	}
	if cfg := mgr.Config(); cfg.SwarmTaskCap() != protocol.DefaultSwarmMaxTasks || cfg.SwarmWorkerCap() != protocol.DefaultSwarmMaxWorkers {
		t.Fatalf("0 means %d tasks and %d workers", cfg.SwarmTaskCap(), cfg.SwarmWorkerCap())
	} else if cfg.SwarmCostCap() != protocol.DefaultSwarmMaxCostUSD || cfg.SwarmMinuteCap() != protocol.DefaultSwarmMaxMinutes {
		t.Fatalf("0 means $%v and %d minutes", cfg.SwarmCostCap(), cfg.SwarmMinuteCap())
	}
}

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

func TestHostLabelAndTaintSettings(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]any{"placement.labels": map[string]any{"gpu": "yes"}, "placement.taints": []any{"ci", "team=web"}, "placement.max_sessions": 4} {
		if _, err := mgr.SetConfigValue(key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	cfg, err := mgr.Reload()
	if err != nil || protocol.FormatHostLabels(cfg.Placement.Labels) != "gpu=yes" || len(cfg.Placement.Taints) != 2 || cfg.Placement.MaxSessions != 4 {
		t.Fatalf("reloaded %+v, %v", cfg.Placement, err)
	}
	for key, bad := range map[string]any{"placement.labels": map[string]any{"a b": "c"}, "placement.taints": []any{"=x"}} {
		if _, err := mgr.SetConfigValue(key, bad); err == nil {
			t.Errorf("accepted %s %v", key, bad)
		}
		if _, err := mgr.UnsetConfigValue(key); err != nil {
			t.Errorf("unset %s: %v", key, err)
		}
	}
	if p := mgr.Config().Placement; len(p.Labels)+len(p.Taints) != 0 || p.MaxSessions != 4 {
		t.Errorf("after unset: %+v", p)
	}
}
