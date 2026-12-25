//go:build !js

package mcp

import (
	"context"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type acquireLockInput struct {
	Resource string `json:"resource,omitempty" jsonschema:"Name of a shared resource such as android-emulator, desktop or port-5173; leave out to lock the repository"`
	Cwd      string `json:"cwd,omitempty" jsonschema:"Folder in the repository to lock (default your working directory)"`
	Reason   string `json:"reason,omitempty" jsonschema:"What you need the lock for, shown to the sessions that wait and back to you when you get it"`
	NoWait   bool   `json:"noWait,omitempty" jsonschema:"Do not join the queue when another session holds the lock"`
}

type releaseLockInput struct {
	Resource string `json:"resource,omitempty" jsonschema:"Name of the resource; leave out for the repository"`
	Cwd      string `json:"cwd,omitempty" jsonschema:"Folder in the repository (default your working directory)"`
}

func (s *Server) registerLockTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	table := s.deps.Locks
	if table == nil {
		return
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_locks",
		Description: "List the locks sessions of this host hold, with who waits for each.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in struct{}) (*sdkmcp.CallToolResult, any, error) {
		return jsonTextResult(table.List()), nil, nil
	})
	if c.caller == "" {
		return
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "acquire_lock",
		Description: "Take a lock other sessions of this host respect. Lock the repository (all its worktrees share one lock) before you merge into or push its main branch or publish a release; lock a named resource before you use something only one session can, such as a device, an emulator or a fixed port. If another session holds it you join a queue: end your turn, and a message wakes you when the lock is yours. Do not lock for editing or testing in your own worktree.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in acquireLockInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := table.Acquire(ctx, protocol.SessionLockRequest{SessionID: c.caller, Resource: in.Resource, Cwd: in.Cwd, Reason: in.Reason, NoWait: in.NoWait})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
	addTool(c, g, &sdkmcp.Tool{
		Name:        "release_lock",
		Description: "Give up a lock you hold, or your place in its queue. The next session in the queue gets it at once. Release as soon as the work it covers is done, also when that work failed.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in releaseLockInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := table.Release(ctx, protocol.SessionLockRequest{SessionID: c.caller, Resource: in.Resource, Cwd: in.Cwd})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}
