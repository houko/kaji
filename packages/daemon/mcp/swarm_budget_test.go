//go:build !js

package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLeadGivesASwarmASmallerBudgetOnly(t *testing.T) {
	b := newSwarmBench(t, 1)
	b.refuse("kaji daemon config set swarm_max_cost_usd 11", map[string]any{"maxCostUsd": 10.5}, part("a", nil))
	b.refuse("kaji daemon config set swarm_max_minutes 121", map[string]any{"maxMinutes": 121}, part("a", nil))
	b.refuse("must be above 0", map[string]any{"maxCostUsd": -1}, part("a", nil))

	b.am.SetSwarmBudgetClock(10*time.Millisecond, 100*time.Millisecond)
	var res swarmResult
	call(t, b.cs, "swarm", map[string]any{"tasks": []any{part("a", nil), part("b", nil)}, "maxMinutes": 10}, &res)
	if res.MaxMinutes != 10 || res.MaxCostUSD != protocol.DefaultSwarmMaxCostUSD || res.Queued != 1 {
		t.Fatalf("%+v", res)
	}
	b.works("a")
	var now swarmStatus
	call(t, b.cs, "update_swarm", map[string]any{}, &now)
	if now.Budget.MaxMinutes != 10 || now.Budget.Minutes <= 0 || now.Budget.Stop != nil {
		t.Fatalf("%+v", now.Budget)
	}
	// When the time is over a stops, and its place does not go to b.
	b.until("the end of the swarm", func() bool { return len(b.am.Swarms()) == 0 })
	b.works()
	log := strings.Join(b.log(), "\n")
	if !strings.Contains(log, "a stopped Swarm time limit reached (10 min)") || !strings.Contains(log, "b stopped Swarm time limit reached") || strings.Contains(log, "b started") {
		t.Fatalf("log:\n%s", log)
	}
}
