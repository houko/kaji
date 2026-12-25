package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentWorker returns the process that runs an agent's sessions; its Worker is nil while there is none. Changes arrive as protocol.MsgAgentWorkerEvent.
func (c *Client) AgentWorker(ctx context.Context, agentID string) (protocol.AgentWorkerStatus, error) {
	var out protocol.AgentWorkerStatus
	return out, c.Call(ctx, protocol.MsgAgentWorkerReq, protocol.AgentWorkerRequest{AgentID: agentID}, &out)
}
