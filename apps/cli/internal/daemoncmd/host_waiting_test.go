//go:build !js

package daemoncmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The command shown for an agent stopped by a usage limit has to continue it.
func TestUsageLimitCommands(t *testing.T) {
	now := time.Now()
	reset := now.Add(time.Hour)
	for name, tt := range map[string]struct {
		limit        *protocol.AgentUsageLimit
		reason, want string
	}{
		"continues at the reset":   {&protocol.AgentUsageLimit{ResetAt: &reset, AutoResume: true}, "usage_limit", "kaji agent resume ag-1 --now"},
		"continuation called off":  {&protocol.AgentUsageLimit{ResetAt: &reset}, "usage_limit", "kaji agent resume ag-1"},
		"reset not known":          {&protocol.AgentUsageLimit{AutoResume: true}, "usage_limit", "kaji agent resume ag-1 --now"},
		"failed for other reasons": {nil, "failed", "kaji logs ag-1 --tail 5"},
	} {
		a := protocol.AgentSnapshot{ID: "ag-1", WorkspaceID: "ws-1", Status: protocol.AgentStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UsageLimit: tt.limit}
		waits := agentWaits([]protocol.Workspace{{ID: "ws-1"}}, []protocol.AgentSnapshot{a}, now)
		if len(waits) != 1 || waits[0].Reason != tt.reason || waits[0].Command != tt.want {
			t.Errorf("%s: %+v, want %s with %q", name, waits, tt.reason, tt.want)
		}
	}
}
