package protocol

import (
	"testing"
	"time"
)

func TestWaitingForResetBucket(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	waiting := SessionSnapshot{ID: "a", WorkspaceID: "w", Status: SessionStatusError, AttentionRequired: true, AttentionReason: AttentionError, UsageLimit: &SessionUsageLimit{RunID: "turn-1", ResetAt: &reset, AutoResume: true, Mode: UsageResumeContinue}}
	if got := SessionStateBucket(waiting); got != BucketWaitingReset {
		t.Fatalf("SessionStateBucket = %q, want %q", got, BucketWaitingReset)
	}
	canceled := waiting
	canceled.UsageLimit = &SessionUsageLimit{RunID: "turn-1", ResetAt: &reset, Mode: UsageResumeContinue}
	if got := SessionStateBucket(canceled); got != BucketFailed {
		t.Fatalf("a canceled continuation is an unread error, got %q", got)
	}
	noTime := waiting
	noTime.UsageLimit = &SessionUsageLimit{RunID: "turn-1", AutoResume: true, Mode: UsageResumeResend}
	if got := SessionStateBucket(noTime); got != BucketFailed {
		t.Fatalf("a limit without a reset time cannot wait, got %q", got)
	}
	running := SessionSnapshot{ID: "b", WorkspaceID: "w", Status: SessionStatusRunning}
	if got := WorkspaceStateBucket([]SessionSnapshot{waiting, running}, "w"); got != BucketRunning {
		t.Fatalf("running outranks waiting for a reset, got %q", got)
	}
	unread := SessionSnapshot{ID: "c", WorkspaceID: "w", Status: SessionStatusIdle, AttentionRequired: true, AttentionReason: AttentionFinished}
	if got := WorkspaceStateBucket([]SessionSnapshot{unread, waiting}, "w"); got != BucketWaitingReset {
		t.Fatalf("waiting for a reset outranks an unread finish, got %q", got)
	}
}
