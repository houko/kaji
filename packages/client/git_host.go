package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitHostRunLimit is longer than the daemon lets a command run, so Call's shorter default does not end one that is quiet for a minute.
const gitHostRunLimit = 20 * time.Minute

// GitHostRun runs one of a Git view's commands on the daemon's machine, writing its output as it arrives; nil writers discard it. It returns the program's exit code, or an error when it did not start or finish; once ctx ends it stops the program and returns ctx's error. req.RunID is chosen here.
func (c *Client) GitHostRun(ctx context.Context, req protocol.GitHostRunRequest, stdout, stderr io.Writer) (int, error) {
	if len(req.Stdin) > protocol.MaxGitHostInputBytes {
		return -1, errors.New("the command's input is too large")
	}
	req.RunID = uuid.NewString()
	runCtx, cancel := context.WithTimeout(ctx, gitHostRunLimit)
	defer cancel()
	stop := func(err error) (int, error) {
		cancelCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		_ = c.Call(cancelCtx, protocol.MsgGitHostCancelReq, protocol.GitHostRunID{RunID: req.RunID}, nil)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return -1, err
	}
	var part protocol.GitHostRunPart
	if err := c.Call(runCtx, protocol.MsgGitHostRunReq, req, &part); err != nil {
		if runCtx.Err() != nil {
			return stop(err)
		}
		return -1, err
	}
	for {
		out, err := protocol.UnpackGitHostOutput(part.Stdout, part.Packed)
		if err != nil {
			return stop(err)
		}
		if stdout != nil && len(out) > 0 {
			if _, err := stdout.Write(out); err != nil {
				return stop(err)
			}
		}
		if stderr != nil && len(part.Stderr) > 0 {
			if _, err := stderr.Write(part.Stderr); err != nil {
				return stop(err)
			}
		}
		if part.Error != "" {
			return -1, errors.New(part.Error)
		}
		if part.Done {
			return part.ExitCode, nil
		}
		part = protocol.GitHostRunPart{}
		if err := c.Call(runCtx, protocol.MsgGitHostReadReq, protocol.GitHostRunID{RunID: req.RunID}, &part); err != nil {
			return stop(err)
		}
	}
}

// GitHostFile accesses a file of a workspace's repository on the daemon's machine. A missing one is an error wrapping fs.ErrNotExist.
func (c *Client) GitHostFile(ctx context.Context, req protocol.GitHostFileRequest) (protocol.GitHostFileResponse, error) {
	var resp protocol.GitHostFileResponse
	if err := c.Call(ctx, protocol.MsgGitHostFileReq, req, &resp); err != nil {
		return resp, err
	}
	if resp.NotExist {
		return resp, fmt.Errorf("%s: %w", req.Path, fs.ErrNotExist)
	}
	return resp, nil
}

// GitHostReadFile reads a whole file of a workspace's repository.
func (c *Client) GitHostReadFile(ctx context.Context, workspaceID, path string) ([]byte, error) {
	var data []byte
	for {
		resp, err := c.GitHostFile(ctx, protocol.GitHostFileRequest{WorkspaceID: workspaceID, Op: protocol.GitHostRead, Path: path, Offset: int64(len(data))})
		if err != nil {
			return nil, err
		}
		data = append(data, resp.Data...)
		if !resp.More || len(resp.Data) == 0 {
			return data, nil
		}
		if len(data) > protocol.MaxGitHostFileBytes {
			return nil, fmt.Errorf("%s is too large", path)
		}
	}
}
