package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListAgentLocks lists the locks agents of the host hold, with who waits for each.
func (c *Client) ListAgentLocks(ctx context.Context) ([]protocol.AgentLock, error) {
	var out []protocol.AgentLock
	err := c.Call(ctx, protocol.MsgAgentLockListReq, struct{}{}, &out)
	return out, err
}

// AcquireAgentLock takes a lock for an agent, or a place in its queue.
func (c *Client) AcquireAgentLock(ctx context.Context, req protocol.AgentLockRequest) (protocol.AgentLockAcquireResult, error) {
	var out protocol.AgentLockAcquireResult
	err := c.Call(ctx, protocol.MsgAgentLockAcquireReq, req, &out)
	return out, err
}

// ReleaseAgentLock gives up an agent's lock or its place in the queue; without an agent it takes the lock from whoever holds it.
func (c *Client) ReleaseAgentLock(ctx context.Context, req protocol.AgentLockRequest) (protocol.AgentLockReleaseResult, error) {
	var out protocol.AgentLockReleaseResult
	err := c.Call(ctx, protocol.MsgAgentLockReleaseReq, req, &out)
	return out, err
}
