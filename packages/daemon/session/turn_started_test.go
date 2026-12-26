//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnStartedAtFollowsTheTurn(t *testing.T) {
	mgr := newOpsTestManager(t)
	perms := subscribePermissions(t, mgr)
	before := time.Now()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "run shell check with permission"})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	running, _ := mgr.Get(ag.ID)
	if at := running.TurnStartedAt; at == nil || at.Before(before) || at.After(time.Now()) {
		t.Fatalf("running turn started at %v, want a time after %v", at, before)
	}
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: perm.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	done := waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
	if done.TurnStartedAt != nil {
		t.Fatalf("the turn ended but still says it started at %v", done.TurnStartedAt)
	}
}

// survivingTurn is a session host that kept one turn running while the daemon was away. The turn ends with end, as res and err say.
type survivingTurn struct {
	turnID string
	end    chan struct{}
	res    providers.TurnResult
	err    error
}

func (h survivingTurn) Wrap(p providers.Provider, _ providers.Adapter) providers.Provider { return p }
func (h survivingTurn) LiveTurns(string) ([]providers.LiveTurn, bool) {
	return []providers.LiveTurn{{ID: h.turnID}}, true
}
func (h survivingTurn) HoldsTurn(_, turnID string) bool                       { return turnID == h.turnID }
func (h survivingTurn) ResumeSession(_ providers.TurnRequest, drained func()) { drained() }
func (h survivingTurn) ResumeTurn(context.Context, providers.TurnRequest, providers.EventSink) (providers.TurnResult, error) {
	<-h.end
	return h.res, h.err
}
func (h survivingTurn) DiscardTurn(string, string) {}
func (h survivingTurn) Prune(func(string) bool)    {}

func TestTurnStartedAtSurvivesRestart(t *testing.T) {
	started := time.Now().Add(-50 * time.Minute).UTC().Truncate(time.Millisecond)
	for _, tc := range []struct {
		name  string
		saved *time.Time
	}{
		{"the previous daemon said when", &started},
		{"an older daemon did not", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			snap, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", TurnStartedAt: tc.saved})
			if err != nil {
				t.Fatal(err)
			}
			prompt, err := st.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: "turn-1", Text: "long work"})
			if err != nil {
				t.Fatal(err)
			}
			want := prompt.Timestamp
			if tc.saved != nil {
				want = started
			}
			host := survivingTurn{turnID: "turn-1", end: make(chan struct{})}
			mgr, err := NewManager(st, providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host))
			if err != nil {
				t.Fatal(err)
			}
			mgr.ReattachSessions()
			if s, _ := mgr.Get(snap.ID); s.TurnStartedAt == nil || !s.TurnStartedAt.Equal(want) {
				t.Errorf("after the restart the turn started at %v, want %v", s.TurnStartedAt, want)
			}
			close(host.end)
			if s := waitSession(t, mgr, snap.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle }); s.TurnStartedAt != nil {
				t.Errorf("the turn ended but still says it started at %v", s.TurnStartedAt)
			}
		})
	}
	t.Run("the restart cut the turn short", func(t *testing.T) {
		st, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", TurnStartedAt: &started}); err != nil {
			t.Fatal(err)
		}
		mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		if s, _ := mgr.Get("se-1"); s.TurnStartedAt != nil {
			t.Fatalf("no turn runs but the session says one started at %v", s.TurnStartedAt)
		}
	})
}
