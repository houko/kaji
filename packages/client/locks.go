package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListSessionLocks lists the locks sessions of the host hold, with who waits for each.
func (c *Client) ListSessionLocks(ctx context.Context) ([]protocol.SessionLock, error) {
	var out []protocol.SessionLock
	err := c.Call(ctx, protocol.MsgSessionLockListReq, struct{}{}, &out)
	return out, err
}

// AcquireSessionLock takes a lock for a session, or a place in its queue.
func (c *Client) AcquireSessionLock(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockAcquireResult, error) {
	var out protocol.SessionLockAcquireResult
	err := c.Call(ctx, protocol.MsgSessionLockAcquireReq, req, &out)
	return out, err
}

// ReleaseSessionLock gives up a session's lock or its place in the queue; without a session it takes the lock from whoever holds it.
func (c *Client) ReleaseSessionLock(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockReleaseResult, error) {
	var out protocol.SessionLockReleaseResult
	err := c.Call(ctx, protocol.MsgSessionLockReleaseReq, req, &out)
	return out, err
}
