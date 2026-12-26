package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteSimulators lists the simulators and emulators installed on the daemon's machine.
func (c *Client) RemoteSimulators(ctx context.Context) ([]protocol.RemoteSimulator, error) {
	var out protocol.RemoteSimulatorList
	err := c.Call(ctx, protocol.MsgRemoteSimulatorsReq, nil, &out)
	return out.Simulators, err
}

// SetRemoteSimulator starts a simulator or shuts it down and returns the list, without waiting for it to be done.
func (c *Client) SetRemoteSimulator(ctx context.Context, req protocol.RemoteSimulatorSetRequest) ([]protocol.RemoteSimulator, error) {
	var out protocol.RemoteSimulatorList
	err := c.Call(ctx, protocol.MsgRemoteSimulatorSetReq, req, &out)
	return out.Simulators, err
}
