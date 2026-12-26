package protocol

import (
	"strings"
	"testing"
)

func BenchmarkBoundTimelineItem_RetryAndRepeatFit(b *testing.B) {
	items := []TimelineItem{
		{
			Type:     TimelineNotification,
			ID:       "n-1",
			TurnID:   "turn-1",
			Severity: "warning",
			Text:     "Retrying after passing failure (attempt 1 of 3)",
			Retry:    &TurnRetry{Attempt: 1, Max: 3, WaitSeconds: 15, Error: "API Error: 529 Overloaded"},
		},
		{
			Type:      TimelineError,
			ID:        "e-1",
			TurnID:    "turn-1",
			ErrorCode: ErrorCodeTurnRepeated,
			Text:      "Stuck repeating the same call — turn stopped",
			Repeat:    &TurnRepeat{Tool: "Bash", Calls: 5},
		},
		{
			Type:         TimelineModelBackup,
			ID:           "h-1",
			TurnID:       "turn-1",
			FromProvider: "claude",
			ToProvider:   "codex",
			Text:         "Switching to backup model",
			Handover:     &ModelHandover{FromModel: "opus", ToModel: "gpt-5", Error: "usage limit"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, it := range items {
			_ = BoundTimelineItem(it)
		}
	}
}

func BenchmarkCutToolOutput_128KB(b *testing.B) {
	out := strings.Repeat("PASS: TestSomething/subtest_case_01 (0.01s) — all assertions passed cleanly\n", 1800)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cut := cutToolOutput(out, TimelineToolCallBudget)
		if len(cut) > TimelineToolCallBudget {
			b.Fatalf("cut len %d > budget", len(cut))
		}
	}
}

func BenchmarkGlanceablePermission(b *testing.B) {
	safeSnap := SessionSnapshot{
		PendingPermissions: []SessionPermissionRequest{
			{ID: "p-1", ToolName: "Bash", Command: "go test -v ./packages/daemon/session/..."},
		},
	}
	riskySnap := SessionSnapshot{
		PendingPermissions: []SessionPermissionRequest{
			{ID: "p-2", ToolName: "Bash", Command: "git push origin main --force"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, _, ok := GlanceablePermission(safeSnap); !ok {
			b.Fatal("expected safe glanceable")
		}
		if _, _, ok := GlanceablePermission(riskySnap); ok {
			b.Fatal("expected risky not glanceable")
		}
	}
}
