package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// StartLoop sends a session a prompt now and then again and again until the loop ends.
func (c *Client) StartLoop(ctx context.Context, req protocol.LoopStartRequest) (protocol.Schedule, error) {
	var out protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleLoopStartReq, req, &out)
}

// StopLoop ends a loop; a run that is under way finishes.
func (c *Client) StopLoop(ctx context.Context, scheduleID string) (protocol.Schedule, error) {
	var out protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleLoopStopReq, protocol.LoopStopRequest{ScheduleID: scheduleID}, &out)
}
