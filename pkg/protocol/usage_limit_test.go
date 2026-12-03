package protocol

import (
	"testing"
	"time"
)

func TestWaitingForResetBucket(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	waiting := AgentSnapshot{ID: "a", WorkspaceID: "w", Status: AgentStatusError, AttentionRequired: true, AttentionReason: AttentionError, UsageLimit: &AgentUsageLimit{RunID: "turn-1", ResetAt: &reset, AutoResume: true, Mode: UsageResumeContinue}}
	if got := AgentStateBucket(waiting); got != BucketWaitingReset {
		t.Fatalf("AgentStateBucket = %q, want %q", got, BucketWaitingReset)
	}
	canceled := waiting
	canceled.UsageLimit = &AgentUsageLimit{RunID: "turn-1", ResetAt: &reset, Mode: UsageResumeContinue}
	if got := AgentStateBucket(canceled); got != BucketFailed {
		t.Fatalf("a canceled continuation is an unread error, got %q", got)
	}
	noTime := waiting
	noTime.UsageLimit = &AgentUsageLimit{RunID: "turn-1", AutoResume: true, Mode: UsageResumeResend}
	if got := AgentStateBucket(noTime); got != BucketFailed {
		t.Fatalf("a limit without a reset time cannot wait, got %q", got)
	}
	running := AgentSnapshot{ID: "b", WorkspaceID: "w", Status: AgentStatusRunning}
	if got := WorkspaceStateBucket([]AgentSnapshot{waiting, running}, "w"); got != BucketRunning {
		t.Fatalf("running outranks waiting for a reset, got %q", got)
	}
	unread := AgentSnapshot{ID: "c", WorkspaceID: "w", Status: AgentStatusIdle, AttentionRequired: true, AttentionReason: AttentionFinished}
	if got := WorkspaceStateBucket([]AgentSnapshot{unread, waiting}, "w"); got != BucketWaitingReset {
		t.Fatalf("waiting for a reset outranks an unread finish, got %q", got)
	}
}
