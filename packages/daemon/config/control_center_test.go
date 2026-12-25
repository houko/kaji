//go:build !js

package config

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// `kaji daemon config set control_center.webhook_url ...` is how the webhook is set up.
func TestControlCenterSetByDottedPath(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for path, raw := range map[string]string{
		"control_center.webhook_url": "http://127.0.0.1:9000/kaji",
		"control_center.secret":      "s3cret",
		"control_center.events":      "[agent.idle, agent.failed]",
	} {
		if _, err := mgr.SetConfigValue(path, ParseConfigScalar(raw)); err != nil {
			t.Fatalf("set %s: %v", path, err)
		}
	}
	if _, err := mgr.SetConfigValue("control_center.events", ParseConfigScalar("[agent.done]")); err == nil {
		t.Fatal("an unknown event was accepted")
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Config().ControlCenter
	if got.WebhookURL != "http://127.0.0.1:9000/kaji" || got.Secret != "s3cret" || !slices.Equal(got.Events, []string{protocol.HookAgentIdle, protocol.HookAgentFailed}) {
		t.Fatalf("webhook = %+v", got)
	}
	if !IsSensitiveKey("control_center.secret") {
		t.Fatal("config get would print the secret")
	}
}
