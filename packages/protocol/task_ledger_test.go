package protocol

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTaskRecordLifecycle(t *testing.T) {
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	step := func() time.Time { at = at.Add(time.Minute); return at }
	var r TaskRecord
	r.SetStatus(TaskQueued, HookSessionState, "", step())
	r.SetStatus(TaskRunning, HookSessionState, "", step())
	r.Phase = "editing"
	r.SetStatus(TaskNeedsInput, HookSessionState, "", step())
	if r.Phase != "" {
		t.Errorf("phase %q of a task that waits", r.Phase)
	}
	r.Needs = []TaskNeed{{Kind: "question"}}
	failed := step()
	r.SetStatus(TaskFailed, HookSessionState, "", failed)
	r.Failure = "the model refused"
	if r.Outcome != TaskFailed || !r.FinishedAt.Equal(failed) || r.Needs != nil {
		t.Fatalf("failed: %+v", r)
	}
	r.SetStatus(TaskArchived, HookSessionState, "", step())
	r.SetStatus(TaskFailed, HookSessionState, "", step())
	if r.Outcome != TaskFailed || !r.FinishedAt.Equal(failed) || r.Failure == "" {
		t.Errorf("out of the archive: %+v", r)
	}
	if r.SetStatus(TaskFailed, HookSessionState, "", step()) {
		t.Error("the same status is no change")
	}
	r.SetStatus(TaskRunning, HookSessionState, "", step())
	if r.Outcome != "" || r.FinishedAt != nil || r.Failure != "" {
		t.Errorf("running again: %+v", r)
	}
	first, last := r.History[0], step()
	for range 2 * MaxTaskEvents {
		r.AddEvent(TaskEvent{At: last, Type: HookPRMerged})
	}
	if len(r.History) != MaxTaskEvents || r.History[0] != first || r.History[MaxTaskEvents-1].Type != HookPRMerged {
		t.Errorf("%d events, from %+v", len(r.History), r.History[0])
	}
}

func TestTaskSummary(t *testing.T) {
	if got := TaskSummary(" Fix\n\tthe  login\x00 "); got != "Fix the login" {
		t.Errorf("summary %q", got)
	}
	got := TaskSummary(strings.Repeat("修", 1<<20))
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != maxTaskSummary {
		t.Errorf("%d characters", utf8.RuneCountInString(got))
	}
}

func TestParseTaskWords(t *testing.T) {
	if s, err := ParseTaskStatus(" Needs_Input "); err != nil || s != TaskNeedsInput {
		t.Errorf("%q, %v", s, err)
	}
	if _, err := ParseTaskStatus("idle"); err == nil || !strings.Contains(err.Error(), "queued, running") {
		t.Errorf("an unknown status: %v", err)
	}
	by := TaskDispatcher{Kind: TaskBySession, SessionID: "se-1", HostName: "desk|1"}
	if got := ParseTaskDispatcher(by.Label()); got != by {
		t.Errorf("%+v", got)
	}
	for _, req := range []TaskAcceptRequest{{Status: TaskAccepted, By: "me"}, {ID: "tk-1", Status: "fine", By: "me"}, {ID: "tk-1", Status: TaskRejected, By: " "}} {
		if req.Normalize() == nil {
			t.Errorf("%+v was taken", req)
		}
	}
}
