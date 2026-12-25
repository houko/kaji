package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestAgentHookState(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	for want, a := range map[string]AgentSnapshot{
		HookStateRunning:      {Status: AgentStatusRunning},
		HookStateNeedsInput:   {Status: AgentStatusRunning, PendingQuestions: []AgentQuestionRequest{{ID: "q"}}},
		HookStateWaiting:      {Status: AgentStatusIdle, WaitingOn: &AgentWaitingOn{Lock: "build"}},
		HookStateWaitingReset: {Status: AgentStatusError, UsageLimit: &AgentUsageLimit{ResetAt: &reset, AutoResume: true, Mode: UsageResumeContinue}},
		HookStateFailed:       {Status: AgentStatusError},
		// An unread finish is still idle: what the user has read does not matter.
		HookStateIdle:     {Status: AgentStatusIdle, AttentionRequired: true, AttentionReason: AttentionFinished},
		HookStateClosed:   {Status: AgentStatusClosed},
		HookStateArchived: {Status: AgentStatusIdle, Archived: true},
	} {
		if got := AgentHookState(a); got != want {
			t.Errorf("state = %s, want %s", got, want)
		}
	}
}

func TestControlCenterConfigValidate(t *testing.T) {
	for _, c := range []ControlCenterConfig{{}, {Secret: "s"}, {WebhookURL: "http://127.0.0.1:9/x"}, {WebhookURL: "https://example.com", Events: HookEventTypes}} {
		if err := c.Validate(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, c := range []ControlCenterConfig{{WebhookURL: "example.com/hunter2"}, {WebhookURL: "ftp://example.com/hunter2"}, {WebhookURL: "http://%zz/hunter2"}, {Events: []string{"agent.done"}}} {
		if err := c.Validate(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%+v: error = %v", c, err)
		}
	}
	if (ControlCenterConfig{}).Wants(HookAgentIdle) {
		t.Error("events wanted without a URL")
	}
}
