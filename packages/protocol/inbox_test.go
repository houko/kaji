package protocol

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestWorkspaceSnoozeWakeTime(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	later := now.Add(3 * time.Hour)
	past := now.Add(-time.Minute)
	tooFar := now.Add(MaxSnoozeAhead + time.Hour)

	if got, err := (WorkspaceSnoozeRequest{Until: &later}).WakeTime(now); err != nil || got == nil || !got.Equal(later) {
		t.Fatalf("timed: %v %v", got, err)
	}
	if got, err := (WorkspaceSnoozeRequest{Indefinite: true}).WakeTime(now); err != nil || !IsSnoozeIndefinite(got) {
		t.Fatalf("indefinite: %v %v", got, err)
	}
	if got, err := (WorkspaceSnoozeRequest{Clear: true, Until: &later}).WakeTime(now); err != nil || got != nil {
		t.Fatalf("clear: %v %v", got, err)
	}
	for name, req := range map[string]WorkspaceSnoozeRequest{"past": {Until: &past}, "too far": {Until: &tooFar}, "empty": {}} {
		if _, err := req.WakeTime(now); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestWorkspaceIsSnoozed(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
	if !(Workspace{SnoozedUntil: &later}).IsSnoozed(now) {
		t.Fatal("future wake time must be snoozed")
	}
	if (Workspace{SnoozedUntil: &earlier}).IsSnoozed(now) || (Workspace{}).IsSnoozed(now) {
		t.Fatal("past or missing wake time must not be snoozed")
	}
	if (Workspace{SnoozedUntil: &later, Archived: true}).IsSnoozed(now) {
		t.Fatal("an archived workspace is never snoozed")
	}
}

func TestPreviewText(t *testing.T) {
	if got := PreviewText("  Fixed the\n\n  flaky   test.\t"); got != "Fixed the flaky test." {
		t.Fatalf("collapse: %q", got)
	}
	long := strings.Repeat("ことば ", 100)
	got := PreviewText(long)
	if n := utf8.RuneCountInString(got); n > PreviewMaxRunes || !strings.HasSuffix(got, "…") {
		t.Fatalf("truncate: %d runes, %q", n, got)
	}
}
