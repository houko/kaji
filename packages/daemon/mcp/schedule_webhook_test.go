//go:build !js

package mcp

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestInspectScheduleShowsWebhookEndpoint(t *testing.T) {
	srv, _, ops := newTestServer(t, protocol.DaemonConfig{})
	ops.schedules = []protocol.Schedule{
		{ID: "sched-hook", Name: "CI", Prompt: "Fix CI", Webhook: &protocol.ScheduleWebhookTrigger{EndpointID: "wh-1", Preset: protocol.WebhookPresetGitHub}},
		{ID: "sched-cron", Name: "Daily", Prompt: "Review", Cron: "0 9 * * *"},
	}
	cs := connect(t, srv, "")
	var out struct {
		Schedule protocol.Schedule         `json:"schedule"`
		Endpoint *protocol.WebhookEndpoint `json:"webhookEndpoint"`
	}
	call(t, cs, "inspect_schedule", map[string]any{"id": "sched-hook"}, &out)
	if out.Endpoint == nil || out.Endpoint.ID != "wh-1" || out.Endpoint.Path != protocol.WebhookPathPrefix+"wh-1" {
		t.Fatalf("webhook endpoint: %+v", out.Endpoint)
	}
	out.Endpoint = nil
	call(t, cs, "inspect_schedule", map[string]any{"id": "sched-cron"}, &out)
	if out.Endpoint != nil || out.Schedule.ID != "sched-cron" {
		t.Fatalf("cron schedule: %+v", out)
	}
}
