package client

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// DaemonBusy returns the work a daemon restart would cut short.
func (c *Client) DaemonBusy(ctx context.Context) (protocol.DaemonBusy, error) {
	var out protocol.DaemonBusy
	return out, c.Call(ctx, protocol.MsgDaemonBusyReq, nil, &out)
}

// PrepareRestart asks the daemon to hold new turns, schedule runs and session moves and answers once the work in flight settled (Ready) or the deadline passed. ctx must outlive the deadline.
func (c *Client) PrepareRestart(ctx context.Context, deadline time.Time) (protocol.DaemonPrepareRestartResponse, error) {
	var out protocol.DaemonPrepareRestartResponse
	return out, c.Call(ctx, protocol.MsgDaemonPrepareRestartReq, protocol.DaemonPrepareRestartRequest{Deadline: deadline}, &out)
}

// CancelPrepareRestart releases the daemon's restart hold, starting the work that waited for it.
func (c *Client) CancelPrepareRestart(ctx context.Context) (protocol.DaemonBusy, error) {
	var out protocol.DaemonBusy
	return out, c.Call(ctx, protocol.MsgDaemonPrepareRestartCancelReq, nil, &out)
}
