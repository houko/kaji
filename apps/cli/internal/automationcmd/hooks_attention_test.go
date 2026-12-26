//go:build !js

package automationcmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHookActivityState(t *testing.T) {
	for _, tc := range []struct{ event, payload, want string }{
		{"Notification", `{"notification_type":"idle_prompt","message":"Claude is waiting"}`, "needs-input"},
		{"Notification", `{"notification_type":"permission_prompt"}`, "needs-input"},
		{"Notification", `{"notification_type":"auth_success"}`, ""},
		{"Notification", `not json`, ""},
		{"Notification", ``, ""},
		{"PostToolUse", `{"tool_name":"Bash"}`, "running"},
		{"PostToolUse", `{"tool_name":"Bash","agent_id":"a1"}`, ""},
		{"Stop", `{}`, "Stop"},
	} {
		path := filepath.Join(t.TempDir(), "stdin")
		if err := os.WriteFile(path, []byte(tc.payload), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := hookActivityState("claude", tc.event, f); got != tc.want {
			t.Errorf("%s with %s reports %q, want %q", tc.event, tc.payload, got, tc.want)
		}
		_ = f.Close()
	}
	if got := hookActivityState("codex", "Stop", nil); got != "Stop" {
		t.Errorf("events of other agents report themselves, got %q", got)
	}
	if got := hookActivityState("claude", "Notification", nil); got != "" {
		t.Errorf("a Notification without a payload reports nothing, got %q", got)
	}
}
