//go:build !js

package daemoncmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The command shown for a session stopped by a usage limit has to continue it.
func TestUsageLimitCommands(t *testing.T) {
	now := time.Now()
	reset := now.Add(time.Hour)
	for name, tt := range map[string]struct {
		limit        *protocol.SessionUsageLimit
		reason, want string
	}{
		"continues at the reset":   {&protocol.SessionUsageLimit{ResetAt: &reset, AutoResume: true}, "usage_limit", "kaji session resume se-1 --now"},
		"continuation called off":  {&protocol.SessionUsageLimit{ResetAt: &reset}, "usage_limit", "kaji session resume se-1"},
		"reset not known":          {&protocol.SessionUsageLimit{AutoResume: true}, "usage_limit", "kaji session resume se-1 --now"},
		"failed for other reasons": {nil, "failed", "kaji logs se-1 --tail 5"},
	} {
		a := protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UsageLimit: tt.limit}
		waits := sessionWaits([]protocol.Workspace{{ID: "ws-1"}}, []protocol.SessionSnapshot{a}, now)
		if len(waits) != 1 || waits[0].Reason != tt.reason || waits[0].Command != tt.want {
			t.Errorf("%s: %+v, want %s with %q", name, waits, tt.reason, tt.want)
		}
	}
}
