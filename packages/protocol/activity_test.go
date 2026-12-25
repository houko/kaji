package protocol

import (
	"testing"
	"time"
)

func TestSessionActivity(t *testing.T) {
	running := func(edit func(*SessionSnapshot)) SessionSnapshot {
		a := SessionSnapshot{Status: SessionStatusRunning, Activity: ActivityTesting}
		if edit != nil {
			edit(&a)
		}
		return a
	}
	for name, tc := range map[string]struct {
		session SessionSnapshot
		want    ActivityKind
	}{
		"the turn says what it does":           {running(nil), ActivityTesting},
		"an older daemon says nothing":         {running(func(a *SessionSnapshot) { a.Activity = "" }), ActivityWorking},
		"a newer daemon says something new":    {running(func(a *SessionSnapshot) { a.Activity = "deploying" }), ActivityWorking},
		"a permission holds the command":       {running(func(a *SessionSnapshot) { a.PendingPermissions = []SessionPermissionRequest{{ID: "p"}} }), ActivityWaiting},
		"a question holds the turn":            {running(func(a *SessionSnapshot) { a.PendingQuestions = []SessionQuestionRequest{{ID: "q"}} }), ActivityWaiting},
		"starting":                             {SessionSnapshot{Status: SessionStatusInitializing}, ActivityWorking},
		"between turns, waits for a lock":      {SessionSnapshot{Status: SessionStatusIdle, WaitingOn: &SessionWaitingOn{Lock: "build"}}, ActivityWaiting},
		"between turns, a subagent runs":       {SessionSnapshot{Status: SessionStatusIdle, ProviderSubagents: []ProviderSubagent{{Status: ProviderSubagentRunning}}}, ActivityWaiting},
		"a usage limit resets":                 {SessionSnapshot{Status: SessionStatusError, UsageLimit: &SessionUsageLimit{AutoResume: true, ResetAt: &time.Time{}}}, ActivityWaiting},
		"done":                                 {SessionSnapshot{Status: SessionStatusIdle}, ActivityIdle},
		"done, but the last kind was left":     {SessionSnapshot{Status: SessionStatusIdle, Activity: ActivityTesting}, ActivityIdle},
		"failed":                               {SessionSnapshot{Status: SessionStatusError}, ActivityIdle},
		"archived while something was pending": {running(func(a *SessionSnapshot) { a.Archived = true }), ActivityIdle},
	} {
		if got := SessionActivity(tc.session); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestMoreTelling(t *testing.T) {
	if got := MoreTelling(ActivityReading, ActivityTesting); got != ActivityTesting {
		t.Errorf("reading and testing: %q", got)
	}
	if got := MoreTelling(ActivityWriting, "deploying"); got != ActivityWriting {
		t.Errorf("writing and an unknown kind: %q", got)
	}
}
