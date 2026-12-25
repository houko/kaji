package protocol

import (
	"testing"
	"time"
)

func TestAgentActivity(t *testing.T) {
	running := func(edit func(*AgentSnapshot)) AgentSnapshot {
		a := AgentSnapshot{Status: AgentStatusRunning, Activity: ActivityTesting}
		if edit != nil {
			edit(&a)
		}
		return a
	}
	for name, tc := range map[string]struct {
		agent AgentSnapshot
		want  ActivityKind
	}{
		"the turn says what it does":           {running(nil), ActivityTesting},
		"an older daemon says nothing":         {running(func(a *AgentSnapshot) { a.Activity = "" }), ActivityWorking},
		"a newer daemon says something new":    {running(func(a *AgentSnapshot) { a.Activity = "deploying" }), ActivityWorking},
		"a permission holds the command":       {running(func(a *AgentSnapshot) { a.PendingPermissions = []AgentPermissionRequest{{ID: "p"}} }), ActivityWaiting},
		"a question holds the turn":            {running(func(a *AgentSnapshot) { a.PendingQuestions = []AgentQuestionRequest{{ID: "q"}} }), ActivityWaiting},
		"starting":                             {AgentSnapshot{Status: AgentStatusInitializing}, ActivityWorking},
		"between turns, waits for a lock":      {AgentSnapshot{Status: AgentStatusIdle, WaitingOn: &AgentWaitingOn{Lock: "build"}}, ActivityWaiting},
		"between turns, a subagent runs":       {AgentSnapshot{Status: AgentStatusIdle, ProviderSubagents: []ProviderSubagent{{Status: ProviderSubagentRunning}}}, ActivityWaiting},
		"a usage limit resets":                 {AgentSnapshot{Status: AgentStatusError, UsageLimit: &AgentUsageLimit{AutoResume: true, ResetAt: &time.Time{}}}, ActivityWaiting},
		"done":                                 {AgentSnapshot{Status: AgentStatusIdle}, ActivityIdle},
		"done, but the last kind was left":     {AgentSnapshot{Status: AgentStatusIdle, Activity: ActivityTesting}, ActivityIdle},
		"failed":                               {AgentSnapshot{Status: AgentStatusError}, ActivityIdle},
		"archived while something was pending": {running(func(a *AgentSnapshot) { a.Archived = true }), ActivityIdle},
	} {
		if got := AgentActivity(tc.agent); got != tc.want {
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
