//go:build !js

package sessioncmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSwarmTaskReasonNamesTheNextTry(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.Local)
	past, soon := now.Add(-time.Second), now.Add(90*time.Second)
	for _, c := range []struct {
		reason string
		next   *time.Time
		want   string
	}{
		{"no host is free", nil, "no host is free"},
		{"no host is free", &past, "no host is free"},
		{"The provider is overloaded.", &soon, "The provider is overloaded; next try at 12:01:30 (in 1m30s)"},
		{"", &soon, "next try at 12:01:30 (in 1m30s)"},
	} {
		if got := swarmTaskReason(protocol.SwarmTaskState{Reason: c.reason, NotBefore: c.next}, now); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
