package client

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// MachineStatus returns the daemon machine's status, parsed field by field; protocol.IsUnsupportedRPCError(err) means the daemon predates machine.status and needs an update.
func (c *Client) MachineStatus(ctx context.Context) (protocol.MachineStatus, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, protocol.MsgMachineStatusReq, nil, &raw); err != nil {
		return protocol.MachineStatus{}, err
	}
	return protocol.ParseMachineStatus(raw)
}

// ResourcesSnapshot returns the machine status, the memory and CPU of every session, terminal and script process tree, and the current host pressure.
func (c *Client) ResourcesSnapshot(ctx context.Context) (protocol.ResourcesSnapshot, error) {
	var out protocol.ResourcesSnapshot
	err := c.Call(ctx, protocol.MsgResourcesSnapshotReq, nil, &out)
	return out, err
}

// EndResource stops a session, terminal or script listed in a snapshot, if it still runs the same process tree.
func (c *Client) EndResource(ctx context.Context, u protocol.ResourceUsage) error {
	return c.Call(ctx, protocol.MsgResourcesEndReq, protocol.ResourcesEndRequest{Kind: u.Kind, ID: u.ID, WorkspaceID: u.WorkspaceID, PID: u.PID}, nil)
}
