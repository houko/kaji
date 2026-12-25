//go:build !js

package config

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// `kaji daemon config set event_webhook.url ...` is how the webhook is set up.
func TestEventWebhookSetByDottedPath(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for path, raw := range map[string]string{
		"event_webhook.url":    "http://127.0.0.1:9000/kaji",
		"event_webhook.secret": "s3cret",
		"event_webhook.events": "[session.idle, session.failed]",
	} {
		if _, err := mgr.SetConfigValue(path, ParseConfigScalar(raw)); err != nil {
			t.Fatalf("set %s: %v", path, err)
		}
	}
	if _, err := mgr.SetConfigValue("event_webhook.events", ParseConfigScalar("[session.done]")); err == nil {
		t.Fatal("an unknown event was accepted")
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Config().EventWebhook
	if got.URL != "http://127.0.0.1:9000/kaji" || got.Secret != "s3cret" || !slices.Equal(got.Events, []string{protocol.HookSessionIdle, protocol.HookSessionFailed}) {
		t.Fatalf("webhook = %+v", got)
	}
	if !IsSensitiveKey("event_webhook.secret") {
		t.Fatal("config get would print the secret")
	}
}
