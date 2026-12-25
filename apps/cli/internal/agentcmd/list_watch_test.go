//go:build !js

package agentcmd

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWatchAgentListFollowsTheActivity(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	// An agent of a running daemon has KAJI_HOME set, which would point the test at that daemon.
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_HOST", d.Addr())
	if got := cmdutil.ResolveWSURL(); got != d.WSURL() {
		t.Fatalf("the test would reach the daemon at %s, not its own at %s", got, d.WSURL())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	lists := make(chan []protocol.AgentSnapshot, 100)
	ended := make(chan error, 1)
	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		ended <- watchAgentList(watchCtx, func(ctx context.Context, cl *client.Client) ([]protocol.AgentSnapshot, error) {
			return listAgents(ctx, cl, agentListOptions{}, nil)
		}, func(agents []protocol.AgentSnapshot) { lists <- agents })
	}()
	until := func(want protocol.ActivityKind) {
		t.Helper()
		for {
			select {
			case agents := <-lists:
				if len(agents) == 1 && agents[0].Activity == want {
					return
				}
			case err := <-ended:
				t.Fatalf("the watch ended before an agent was %q: %v", want, err)
			case <-ctx.Done():
				t.Fatalf("no list showed an agent that is %q", want)
			}
		}
	}

	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// The demo agent follows a log that never ends.
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: "hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	until(protocol.ActivityWaiting)
	if err := cl.AbortAgent(ctx, ws.Agent.ID); err != nil {
		t.Fatal(err)
	}
	until(protocol.ActivityIdle)

	stop()
	if err := <-ended; err != nil {
		t.Fatalf("an interrupted watch failed: %v", err)
	}
}
