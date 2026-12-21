//go:build !js

package fixture

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentKeepsRunning fails the test unless the agent's turn is still going a moment later: a stop would end it at once.
func AgentKeepsRunning(t *testing.T, cl *client.Client, agentID, after string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wait, err := cl.WaitForFinish(ctx, agentID, 1500)
	if err != nil {
		t.Fatal(err)
	}
	if !wait.TimedOut || wait.Agent.Status != protocol.AgentStatusRunning {
		t.Fatalf("after %s the agent stopped: timedOut=%v status=%s", after, wait.TimedOut, wait.Agent.Status)
	}
}
