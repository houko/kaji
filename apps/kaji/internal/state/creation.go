package state

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newIdempotencyKey names one user-initiated creation, so a resend after a dropped connection replays it instead of creating twice.
func newIdempotencyKey(kind protocol.CreationKind) string {
	return string(kind) + "-" + uuid.NewString()
}

// newClientMessageID names one composer send; the daemon uses it as the user row ID and delivers it once.
func newClientMessageID() string {
	return "cm-" + uuid.NewString()
}

// creationTimeout is how long a workspace creation is waited for. The daemon answers as soon as it is done or has failed, and gives git thirty minutes for the worktree alone, so giving up any earlier would report a failure for a creation that still succeeds.
const creationTimeout = 45 * time.Minute

// reconnectTimeout is how long a request waits for the host to come back after the connection dropped.
const reconnectTimeout = 2 * time.Minute

// callAcrossReconnect runs fn on the daemon client and, when the socket drops before the reply, waits for the reconnect and resends until window elapses or the host stays away for reconnectTimeout. fn must be idempotent (an idempotencyKey or clientMessageId request).
func (s *AppState) callAcrossReconnect(window time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	s.mu.Lock()
	host := s.clientHostID
	s.mu.Unlock()
	return s.callOnHost(host, window, fn)
}

func (s *AppState) callOnHost(host string, window time.Duration, fn func(context.Context, *client.Client) error) error {
	deadline := time.Now().Add(window)
	cl := s.WaitClient(5 * time.Second)
	if cl == nil {
		return errNotConnected
	}
	for {
		s.mu.Lock()
		match := s.client == cl && s.clientHostID == host
		s.mu.Unlock()
		if !match {
			return errNotConnected
		}
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		err := fn(ctx, cl)
		cancel()
		if err == nil || !errors.Is(err, client.ErrConnectionLost) {
			return err
		}
		next := s.waitReplacementClient(cl, min(time.Until(deadline), reconnectTimeout))
		if next == nil {
			return err
		}
		cl = next
	}
}

// requestWorkspace has the daemon create the workspace of req, which carries an idempotency key, and waits for it.
func (s *AppState) requestWorkspace(req protocol.CreateWorkspaceRequest) (resp protocol.CreateWorkspaceResponse, err error) {
	err = s.callAcrossReconnect(creationTimeout, func(ctx context.Context, cl *client.Client) error {
		var err error
		resp, err = cl.CreateWorkspace(ctx, req)
		return err
	})
	return resp, err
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
	if s.Home != nil {
		s.Home.progress(snap)
	}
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
