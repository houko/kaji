package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListTasks lists the task records of all hosts that the daemon knows.
func (c *Client) ListTasks(ctx context.Context, req protocol.TaskListRequest) (protocol.TaskListResponse, error) {
	var out protocol.TaskListResponse
	err := c.Call(ctx, protocol.MsgTaskListReq, req, &out)
	return out, err
}

// GetTask reads one task record with its history, by its ID or the beginning of it, its key or its session.
func (c *Client) GetTask(ctx context.Context, id string) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskGetReq, protocol.TaskGetRequest{ID: id}, &out)
	return out, err
}

// AcceptTask records the outcome of an acceptance check.
func (c *Client) AcceptTask(ctx context.Context, req protocol.TaskAcceptRequest) (protocol.TaskRecord, error) {
	var out protocol.TaskRecord
	err := c.Call(ctx, protocol.MsgTaskAcceptReq, req, &out)
	return out, err
}
