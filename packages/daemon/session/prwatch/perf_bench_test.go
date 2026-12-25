//go:build !js

package prwatch

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPRWatchDiffNoChange(b *testing.B) {
	const numChecks = 30
	const numActivity = 500
	checks := make([]protocol.ChangeRequestCheck, numChecks)
	for i := range numChecks {
		checks[i] = protocol.ChangeRequestCheck{
			ID:    fmt.Sprintf("chk-%d", i),
			Name:  fmt.Sprintf("CI Job %d", i),
			State: "passed",
		}
	}
	activity := make([]protocol.ChangeRequestActivity, numActivity)
	seen := make([]string, numActivity)
	for i := range numActivity {
		id := fmt.Sprintf("act-%d", i)
		seen[i] = id
		activity[i] = protocol.ChangeRequestActivity{
			ID:      id,
			Kind:    "comment",
			Message: "Review comment text",
		}
	}
	mergeable := true
	g := &group{
		Forge: "github",
		URL:   "https://github.com/acme/widgets/pull/42",
		Snapshot: protocol.ChangeRequestStatus{
			State:       "open",
			HeadSha:     "abc123def456",
			ChecksState: "passed",
			Mergeable:   &mergeable,
			Checks:      checks,
		},
		SeenActivity: seen,
	}
	next := protocol.ChangeRequestSnapshot{
		ChangeRequestStatus: g.Snapshot,
		Activity:            activity,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		changes, _ := describeUpdate(g, next)
		if len(changes) != 0 {
			b.Fatalf("expected 0 changes, got %d", len(changes))
		}
	}
}
