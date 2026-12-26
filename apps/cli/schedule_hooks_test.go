//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIScheduleHooksLogAndTest(t *testing.T) {
	d := startCLIDaemon(t)
	sc := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "create", "hello", "--provider", "demo", "--cwd", t.TempDir(), "--webhook", "github", "--webhook-events", "push")
	id := sc.Webhook.EndpointID
	res := cliJSON[protocol.WebhookTest](t, d.Addr(), "schedule", "hooks", "--test", id)
	if !res.Arrived || res.Result != protocol.WebhookResultQueued || res.Event != "push" {
		t.Fatalf("test %+v", res)
	}
	res = cliJSON[protocol.WebhookTest](t, d.Addr(), "schedule", "hooks", "--test", id, "--event", "issues.opened")
	if res.Result != protocol.WebhookResultFiltered {
		t.Fatalf("test of another event %+v", res)
	}
	log := cliJSON[[]protocol.WebhookDelivery](t, d.Addr(), "schedule", "hooks", "--log", id)
	if len(log) != 2 || log[0].Label() != "issues.opened" || !log[1].Test {
		t.Fatalf("log %+v", log)
	}
}
