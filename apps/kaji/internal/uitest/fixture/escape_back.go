//go:build !js

package fixture

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionKeepsRunning fails the test unless the session's turn is still going a moment later: a stop would end it at once.
func SessionKeepsRunning(t *testing.T, cl *client.Client, sessionID, after string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wait, err := cl.WaitForFinish(ctx, sessionID, 1500)
	if err != nil {
		t.Fatal(err)
	}
	if !wait.TimedOut || wait.Session.Status != protocol.SessionStatusRunning {
		t.Fatalf("after %s the session stopped: timedOut=%v status=%s", after, wait.TimedOut, wait.Session.Status)
	}
}
