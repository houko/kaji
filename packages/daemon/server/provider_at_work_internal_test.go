//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// waitingProvider works on a turn until the test lets it end.
type waitingProvider struct {
	*providers.MockProvider
	started, end chan struct{}
}

func (p waitingProvider) RunTurn(ctx context.Context, _ providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	close(p.started)
	select {
	case <-p.end:
	case <-ctx.Done():
	}
	return providers.TurnResult{}, nil
}

func TestAgentAtWorkIsNotUpdated(t *testing.T) {
	prov := waitingProvider{providers.NewMockProvider(), make(chan struct{}), make(chan struct{})}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{prov}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Work"}); err != nil {
		t.Fatal(err)
	}
	<-prov.started
	if res, err := cl.UpdateIdleProvider(ctx, "demo"); err != nil || !res.Busy {
		t.Fatalf("update of an agent at work = %+v, %v", res, err)
	}
	close(prov.end)
	// Once it is idle the update is tried, which the demo has none of.
	for {
		res, err := cl.UpdateIdleProvider(ctx, "demo")
		if err != nil && !res.Busy {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("the agent still counts as working")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
