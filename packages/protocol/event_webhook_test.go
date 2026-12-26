package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestSessionHookState(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	for want, a := range map[string]SessionSnapshot{
		HookStateRunning:      {Status: SessionStatusRunning},
		HookStateNeedsInput:   {Status: SessionStatusRunning, PendingQuestions: []SessionQuestionRequest{{ID: "q"}}},
		HookStateWaiting:      {Status: SessionStatusIdle, WaitingOn: &SessionWaitingOn{Lock: "build"}},
		HookStateWaitingReset: {Status: SessionStatusError, UsageLimit: &SessionUsageLimit{ResetAt: &reset, AutoResume: true, Mode: UsageResumeContinue}},
		HookStateFailed:       {Status: SessionStatusError},
		HookStateWaitingInput: {Status: SessionStatusIdle},
		// An unread finish is done too: what the user has read does not matter.
		HookStateDone:     {Status: SessionStatusIdle, LastSequence: 1, AttentionRequired: true, AttentionReason: AttentionFinished},
		HookStateClosed:   {Status: SessionStatusClosed},
		HookStateArchived: {Status: SessionStatusIdle, Archived: true},
	} {
		if got := SessionHookState(a); got != want {
			t.Errorf("state = %s, want %s", got, want)
		}
	}
}

// What still needs someone or something is never called done, so it is neither left out of the counts nor archived.
func TestSessionHookStateBetweenTurns(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*SessionSnapshot)
		want   string
	}{
		"finished":                  {func(*SessionSnapshot) {}, HookStateDone},
		"never got a message":       {func(a *SessionSnapshot) { a.LastSequence = 0 }, HookStateWaitingInput},
		"closed without a message":  {func(a *SessionSnapshot) { a.LastSequence, a.Status = 0, SessionStatusClosed }, HookStateClosed},
		"paused goal":               {func(a *SessionSnapshot) { a.Goal = &SessionGoal{Status: GoalPaused} }, HookStateWaitingInput},
		"blocked goal":              {func(a *SessionSnapshot) { a.Goal = &SessionGoal{Status: GoalBlocked} }, HookStateWaitingInput},
		"goal at its budget":        {func(a *SessionSnapshot) { a.Goal = &SessionGoal{Status: GoalBudgetLimited} }, HookStateWaitingInput},
		"proposed move":             {func(a *SessionSnapshot) { a.MoveProposal = &SessionMoveProposal{} }, HookStateWaitingInput},
		"proposed rule":             {func(a *SessionSnapshot) { a.RuleProposals = make([]RuleProposal, 1) }, HookStateWaitingInput},
		"rule of a closed session":  {func(a *SessionSnapshot) { a.RuleProposals, a.Status = make([]RuleProposal, 1), SessionStatusClosed }, HookStateWaitingInput},
		"cut off by a restart":      {func(a *SessionSnapshot) { a.LastError = "interrupted" }, HookStateWaitingInput},
		"stopped at its limit":      {func(a *SessionSnapshot) { a.Limits = &SessionLimits{Stop: &TurnLimit{}} }, HookStateWaitingInput},
		"queue that does not start": {func(a *SessionSnapshot) { a.QueuedMessages = make([]QueuedMessage, 1) }, HookStateWaitingInput},
		"later message":             {func(a *SessionSnapshot) { a.LaterMessages = make([]LaterMessage, 1) }, HookStateWaiting},
		"later message, no turn":    {func(a *SessionSnapshot) { a.LaterMessages, a.LastSequence = make([]LaterMessage, 1), 0 }, HookStateWaiting},
	} {
		a := SessionSnapshot{Status: SessionStatusIdle, LastSequence: 3}
		tc.change(&a)
		got := SessionHookState(a)
		if got != tc.want {
			t.Errorf("%s: state = %s, want %s", name, got, tc.want)
		}
		if finished := tc.want == HookStateDone || tc.want == HookStateClosed; SessionStateFinished(got) != finished {
			t.Errorf("%s: finished = %v", name, !finished)
		}
	}
}

func TestSessionKeptText(t *testing.T) {
	for want, k := range map[string]SessionKept{
		"uncommitted changes":         {Cause: KeepUncommitted},
		"1 commit on no remote":       {Cause: KeepUnpushed, Commits: 1},
		"2 commits on no remote":      {Cause: KeepUnpushed, Commits: 2},
		"pull request #7 is open":     {Cause: KeepOpenPR, PullRequest: 7},
		"branch feat/x is not merged": {Cause: KeepUnmerged, Branch: "feat/x"},
		"git could not be read":       {Cause: KeepGitUnknown},
	} {
		if got := k.Text(); got != want {
			t.Errorf("text = %q, want %q", got, want)
		}
	}
}

func TestArchiveFinishedDelay(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 24 * time.Hour, "off": 0, " OFF ": 0, "false": 0, "0": 0, "90m": 90 * time.Minute, "3d": 72 * time.Hour} {
		if got, err := (DaemonConfig{ArchiveFinishedAfter: raw}).ArchiveFinishedDelay(); err != nil || got != want {
			t.Errorf("%q = %s, %v; want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"-1h", "soon"} {
		if _, err := (DaemonConfig{ArchiveFinishedAfter: raw}).ArchiveFinishedDelay(); err == nil || !strings.Contains(err.Error(), "archive_finished_after") {
			t.Errorf("%q: error = %v", raw, err)
		}
	}
}

func TestEventWebhookConfigValidate(t *testing.T) {
	for _, c := range []EventWebhookConfig{{}, {Secret: "s"}, {URL: "http://127.0.0.1:9/x"}, {URL: "https://example.com", Events: EventWebhookTypes}} {
		if err := c.Validate(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, c := range []EventWebhookConfig{{URL: "example.com/hunter2"}, {URL: "ftp://example.com/hunter2"}, {URL: "http://%zz/hunter2"}, {Events: []string{"session.done"}}} {
		if err := c.Validate(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%+v: error = %v", c, err)
		}
	}
	if (EventWebhookConfig{}).Wants(HookSessionIdle) {
		t.Error("events wanted without a URL")
	}
}
