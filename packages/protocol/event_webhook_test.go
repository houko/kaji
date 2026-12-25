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
		// An unread finish is still idle: what the user has read does not matter.
		HookStateIdle:     {Status: SessionStatusIdle, AttentionRequired: true, AttentionReason: AttentionFinished},
		HookStateClosed:   {Status: SessionStatusClosed},
		HookStateArchived: {Status: SessionStatusIdle, Archived: true},
	} {
		if got := SessionHookState(a); got != want {
			t.Errorf("state = %s, want %s", got, want)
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
