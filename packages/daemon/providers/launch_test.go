//go:build !js

package providers

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestApplyLaunchWrapAndEnv(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	cmd := exec.Command("sh", "-c", `printf '%s|%s' "$PLUGIN_ENV" "$WRAPPED"`)
	applyLaunch(cmd, TurnRequest{LaunchEnv: map[string]string{"PLUGIN_ENV": "on"}, Wrap: []string{"/usr/bin/env", "WRAPPED=yes"}})
	if cmd.Path != "/usr/bin/env" || cmd.Args[0] != "/usr/bin/env" || !strings.HasSuffix(cmd.Args[2], "sh") {
		t.Fatalf("wrap not applied: path=%s args=%v", cmd.Path, cmd.Args)
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run wrapped command: %v", err)
	}
	if string(out) != "on|yes" {
		t.Fatalf("unexpected output %q", out)
	}

	plain := exec.Command("sh", "-c", "true")
	applyLaunch(plain, TurnRequest{})
	if plain.Env != nil || len(plain.Args) != 3 {
		t.Fatalf("a turn without plugin launch state must leave the command alone: %+v", plain.Args)
	}
	if !SupportsLaunchWrap(NewClaudeProvider(protocol.ProviderUserConf{})) || SupportsLaunchWrap(NewMockProvider()) {
		t.Fatal("unexpected launch wrap support")
	}
}
