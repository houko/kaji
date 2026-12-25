package client

import (
	"context"
	"crypto/sha256"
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

// GitHostConnect finds a connection to the daemon a command runs on: lost is nil at first, and then the connection that ended, whose successor it waits for. It gives up with an error.
type GitHostConnect func(ctx context.Context, lost *Client) (*Client, error)

// GitHostRun is GitHostRunOver on this connection alone.
func (c *Client) GitHostRun(ctx context.Context, req protocol.GitHostRunRequest, stdout, stderr io.Writer) (int, error) {
	return GitHostRunOver(ctx, func(_ context.Context, lost *Client) (*Client, error) {
		if lost != nil {
			return nil, ErrConnectionLost
		}
		return c, nil
	}, req, stdout, stderr)
}

// GitHostRunOver runs one of a Git view's commands on the daemon's machine, writing its output as it arrives; nil writers discard it. It returns the program's exit code, or an error when it did not start or finish; once ctx ends it stops the program and returns ctx's error. The program does not end with the connection, and its answer is read on the next one that connect finds. Without one it goes on and the error is that of connect. req.RunID is chosen here.
func GitHostRunOver(ctx context.Context, connect GitHostConnect, req protocol.GitHostRunRequest, stdout, stderr io.Writer) (int, error) {
	if len(req.Stdin) > protocol.MaxGitHostInputBytes {
		return -1, errors.New("the command's input is too large")
	}
	cl, err := connect(ctx, nil)
	if err != nil {
		return -1, err
	}
	req.RunID = uuid.NewString()
	runCtx, cancel := context.WithTimeout(ctx, gitHostRunLimit)
	defer cancel()
	// next asks for a part, again on another connection if this one is lost first. lost is set when there is none.
	lost := false
	next := func(msgType string, in any) (part protocol.GitHostRunPart, err error) {
		for {
			part = protocol.GitHostRunPart{}
			if err = cl.Call(runCtx, msgType, in, &part); !errors.Is(err, ErrConnectionLost) {
				return part, err
			}
			reconnected, connectErr := cl.reconnected(runCtx, connect)
			if connectErr != nil {
				lost = true
				return part, connectErr
			}
			cl = reconnected
		}
	}
	stop := func(err error) (int, error) {
		stopGitHostRun(ctx, cl, connect, req.RunID)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return -1, err
	}
	part, err := next(protocol.MsgGitHostRunReq, req)
	if err != nil {
		if runCtx.Err() != nil {
			return stop(err)
		}
		return -1, err
	}
	for received := 1; ; received++ {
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
		if part, err = next(protocol.MsgGitHostReadReq, protocol.GitHostRunID{RunID: req.RunID, Part: received}); err != nil {
			if lost && runCtx.Err() == nil {
				return -1, err
			}
			return stop(err)
		}
	}
}

// reconnected waits for the connection after this one, to the same daemon process: another one knows nothing of the runs, and would start a command a second time.
func (c *Client) reconnected(ctx context.Context, connect GitHostConnect) (*Client, error) {
	next, err := connect(ctx, c)
	if err != nil {
		return nil, err
	}
	if was, is := c.ServerInfo(), next.ServerInfo(); was.ServerID != is.ServerID || was.Generation != is.Generation {
		return nil, errors.New("the daemon restarted while the command ran")
	}
	return next, nil
}

// stopGitHostRun stops a run although ctx, which it ran in, has ended. Without a connection it does so as soon as there is one.
func stopGitHostRun(ctx context.Context, cl *Client, connect GitHostConnect, runID string) {
	ctx = context.WithoutCancel(ctx)
	call := func(cl *Client) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return cl.Call(ctx, protocol.MsgGitHostCancelReq, protocol.GitHostRunID{RunID: runID}, nil)
	}
	if err := call(cl); !errors.Is(err, ErrConnectionLost) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, gitHostRunLimit)
		defer cancel()
		if next, err := cl.reconnected(ctx, connect); err == nil {
			_ = call(next)
		}
	}()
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

// GitHostReadFile reads a whole file of a workspace's repository. known is what the caller read of it before, or nil: a file that still holds that is not sent again.
func (c *Client) GitHostReadFile(ctx context.Context, workspaceID, path string, known []byte) ([]byte, error) {
	var knownSum []byte
	if len(known) > 0 {
		sum := sha256.Sum256(known)
		knownSum = sum[:]
	}
	return c.GitHostReadFileHashed(ctx, workspaceID, path, known, knownSum)
}

// GitHostReadFileHashed is GitHostReadFile with a precomputed SHA-256 digest of known so callers caching file contents do not re-hash them on every reload.
func (c *Client) GitHostReadFileHashed(ctx context.Context, workspaceID, path string, known, knownSum []byte) ([]byte, error) {
	req := protocol.GitHostFileRequest{WorkspaceID: workspaceID, Op: protocol.GitHostRead, Path: path, Known: knownSum}
	var data []byte
	for {
		resp, err := c.GitHostFile(ctx, req)
		if err != nil {
			return nil, err
		}
		if resp.Same {
			return known, nil
		}
		part, err := protocol.UnpackGitHostOutput(resp.Data, resp.Packed)
		if err != nil {
			return nil, err
		}
		if data == nil {
			if !resp.More || len(part) == 0 {
				return part, nil
			}
			capHint := len(part) * 2
			if resp.Size > int64(capHint) && resp.Size <= protocol.MaxGitHostFileBytes {
				capHint = int(resp.Size)
			}
			data = make([]byte, 0, capHint)
		}
		data = append(data, part...)
		if !resp.More || len(part) == 0 {
			return data, nil
		}
		if len(data) > protocol.MaxGitHostFileBytes {
			return nil, fmt.Errorf("%s is too large", path)
		}
		req.Known, req.Offset = nil, int64(len(data))
	}
}
