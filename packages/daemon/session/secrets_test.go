//go:build !js

package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPermissionRequestMasksSecrets(t *testing.T) {
	const value = "tok-9b1e57c3d2"
	sink := &managerSink{red: secrets.NewRedactor(map[string]string{"API_TOKEN": value})}
	input := map[string]any{"command": "curl -H 'Authorization: Bearer " + value + "' https://example.test", "args": []any{value}}
	req := sink.redactPermission(protocol.SessionPermissionRequest{
		ToolName: "Bash",
		Title:    "Run curl with " + value,
		Command:  "curl -H 'Authorization: Bearer " + value + "' https://example.test",
		Input:    input,
	})
	b, _ := json.Marshal(req)
	if strings.Contains(string(b), value) {
		t.Fatalf("permission request carries the value: %s", b)
	}
	if !strings.Contains(req.Command, protocol.RedactedMarker("API_TOKEN")) {
		t.Fatalf("command = %q, want the marker", req.Command)
	}
	if !strings.Contains(input["command"].(string), value) {
		t.Fatal("masking changed the provider's own copy of the input")
	}
	if got := (&managerSink{}).redactPermission(protocol.SessionPermissionRequest{Command: value}); got.Command != value {
		t.Fatalf("a sink without secrets changed the request: %q", got.Command)
	}
}
