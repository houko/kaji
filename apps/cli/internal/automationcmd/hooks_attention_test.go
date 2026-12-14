//go:build !js

package automationcmd

import (
	"strings"
	"testing"
)

func TestClaudeNotificationState(t *testing.T) {
	cases := map[string]string{
		`{"notification_type":"idle_prompt","message":"Claude is waiting"}`: "needs-input",
		`{"notification_type":"permission_prompt"}`:                         "",
		`not json`: "",
		``:         "",
	}
	for in, want := range cases {
		if got := claudeNotificationState(strings.NewReader(in)); got != want {
			t.Errorf("claudeNotificationState(%q) = %q, want %q", in, got, want)
		}
	}
	if got := hookActivityState("codex", "Stop", nil); got != "Stop" {
		t.Errorf("non-Notification events report themselves, got %q", got)
	}
	if got := hookActivityState("claude", "Notification", nil); got != "" {
		t.Errorf("a Notification without a payload reports nothing, got %q", got)
	}
}
