package state

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// newIdempotencyKey names one user-initiated creation, so a resend after a dropped connection replays it instead of creating twice.
func newIdempotencyKey(kind protocol.CreationKind) string {
	return string(kind) + "-" + uuid.NewString()
}

// newClientMessageID names one composer send; the daemon uses it as the user row ID and delivers it once.
func newClientMessageID() string {
	return "cm-" + uuid.NewString()
}

// callAcrossReconnect runs fn on the daemon client and, when the socket drops before the reply, waits for the reconnect and resends until window elapses. fn must be idempotent (an idempotencyKey or clientMessageId request).
func (s *AppState) callAcrossReconnect(window time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	deadline := time.Now().Add(window)
	cl := s.WaitClient(5 * time.Second)
	if cl == nil {
		return errors.New("Not connected to daemon")
	}
	for {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		err := fn(ctx, cl)
		cancel()
		if err == nil || !errors.Is(err, client.ErrConnectionLost) {
			return err
		}
		next := s.waitReplacementClient(cl, time.Until(deadline))
		if next == nil {
			return err
		}
		cl = next
	}
}

// waitReplacementClient waits for a connected client other than stale.
func (s *AppState) waitReplacementClient(stale *client.Client, timeout time.Duration) *client.Client {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cl := s.Client(); cl != nil && cl != stale {
			return cl
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// applyCreationUpdate advances the in-flight workspace creation shown by the New Workspace dialog; stale revisions and other keys are ignored.
func (s *AppState) applyCreationUpdate(snap protocol.CreationSnapshot) {
	cur := s.WorkspaceCreation.GetUntracked()
	if snap.Kind != protocol.CreationKindWorkspace || cur == nil || cur.IdempotencyKey != snap.IdempotencyKey || snap.Revision < cur.Revision {
		return
	}
	s.WorkspaceCreation.Set(&snap)
}

// finishWorkspaceCreation clears the in-flight creation if it is still the one keyed by key.
func (s *AppState) finishWorkspaceCreation(key string) {
	if cur := s.WorkspaceCreation.GetUntracked(); cur != nil && cur.IdempotencyKey == key {
		s.WorkspaceCreation.Set(nil)
	}
}

// CreatingWorkspace reports whether a New Workspace creation is in flight.
func (s *AppState) CreatingWorkspace() bool {
	return s.WorkspaceCreation.Get() != nil
}
