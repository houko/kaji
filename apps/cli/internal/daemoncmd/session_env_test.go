//go:build !js

package daemoncmd

import (
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
)

func TestDaemonLeavesTheSessionItWasStartedFrom(t *testing.T) {
	for _, name := range append([]string{agent.EnvAgentID, agent.EnvAgentCwd, agent.EnvWorkspaceID}, sessionEnv...) {
		t.Setenv(name, "caller")
	}
	kept := []string{"KAJI_HOME", "KAJI_CLI_PATH", "ANTHROPIC_API_KEY", "HTTPS_PROXY", "SSH_AUTH_SOCK"}
	for _, name := range kept {
		t.Setenv(name, "kept")
	}
	leaveCallerSession()
	for _, name := range append([]string{agent.EnvAgentID, agent.EnvAgentCwd, agent.EnvWorkspaceID}, sessionEnv...) {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s is still %q", name, v)
		}
	}
	for _, name := range kept {
		if os.Getenv(name) != "kept" {
			t.Errorf("%s was dropped", name)
		}
	}
}
