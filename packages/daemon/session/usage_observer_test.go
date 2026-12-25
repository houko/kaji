//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// rateLimitProvider reports one usage observation per turn, as Claude's rate_limit_event does.
type rateLimitProvider struct{ providers.Provider }

func (rateLimitProvider) ID() string { return "rl-test" }

func (p rateLimitProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.Provider.Snapshot(ctx)
	s.Provider = "rl-test"
	return s
}

func (rateLimitProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if o, ok := sink.(providers.UsageObserverSink); ok {
		o.OnUsageObserved(usage.Observation{Provider: "claude", Windows: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 64}}})
	}
	sink.OnAssistantDelta("done")
	return providers.TurnResult{LastText: "done"}, nil
}

func TestManagerForwardsObservedUsage(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(rateLimitProvider{Provider: providers.NewMockProvider()})
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}

	type got struct {
		sessionID string
		obs       usage.Observation
	}
	ch := make(chan got, 1)
	mgr.SetUsageObserver(func(sessionID string, obs usage.Observation) { ch <- got{sessionID, obs} })

	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "rl-test", Mode: "default"},
		Prompt:      "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case g := <-ch:
		if g.sessionID != ag.ID || g.obs.Provider != "claude" || len(g.obs.Windows) != 1 || g.obs.Windows[0].UsedPercent != 64 {
			t.Fatalf("unexpected observation: %+v", g)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("observed usage never reached the manager's observer")
	}
}
