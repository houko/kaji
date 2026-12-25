package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ControlStatus returns the agents and the load of the daemon and of its connected hosts, as the daemon's control center knows them.
func (c *Client) ControlStatus(ctx context.Context) (protocol.ControlStatus, error) {
	var out protocol.ControlStatus
	err := c.Call(ctx, protocol.MsgControlStatusReq, nil, &out)
	return out, err
}
