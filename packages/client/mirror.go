package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Mirror a connected host's workspace into a local checkout ---

// StartMirror mirrors a workspace of a connected host into a local checkout, once or live; with DryRun it only checks the request and returns the mirror it would start.
func (c *Client) StartMirror(ctx context.Context, req protocol.MirrorStartRequest) (protocol.MirrorSnapshot, error) {
	var out protocol.MirrorSnapshot
	err := c.Call(ctx, protocol.MsgMirrorStartReq, req, &out)
	return out, err
}

// PauseMirror pauses a mirror, or resumes it when paused is false.
func (c *Client) PauseMirror(ctx context.Context, mirrorID string, paused bool) (protocol.MirrorSnapshot, error) {
	var out protocol.MirrorSnapshot
	err := c.Call(ctx, protocol.MsgMirrorPauseReq, protocol.MirrorPauseRequest{MirrorID: mirrorID, Paused: paused}, &out)
	return out, err
}

// StopMirror stops a mirror; restore switches its checkout back to the branch it was on first.
func (c *Client) StopMirror(ctx context.Context, mirrorID string, restore bool) error {
	return c.Call(ctx, protocol.MsgMirrorStopReq, protocol.MirrorStopRequest{MirrorID: mirrorID, Restore: restore}, nil)
}

// ListMirrors returns the daemon's mirrors.
func (c *Client) ListMirrors(ctx context.Context) ([]protocol.MirrorSnapshot, error) {
	var out []protocol.MirrorSnapshot
	err := c.Call(ctx, protocol.MsgMirrorListReq, nil, &out)
	return out, err
}

// WorkspaceMirrorPackage asks the daemon for a workspace's code state; the parts it packs are then fetched with DownloadMirrorPart.
func (c *Client) WorkspaceMirrorPackage(ctx context.Context, req protocol.WorkspaceMirrorPackageRequest) (protocol.WorkspaceMirrorPackage, error) {
	var out protocol.WorkspaceMirrorPackage
	err := c.Call(ctx, protocol.MsgWorkspaceMirrorPackageReq, req, &out)
	return out, err
}

// UnsubscribeWorkspaceMirror ends this session's workspace.mirror.changed subscription of a workspace.
func (c *Client) UnsubscribeWorkspaceMirror(ctx context.Context, workspaceID string) error {
	return c.Call(ctx, protocol.MsgWorkspaceMirrorUnsubscribeReq, protocol.WorkspaceMirrorUnsubscribeRequest{WorkspaceID: workspaceID}, nil)
}

// DownloadMirrorPart streams one part of a workspace mirror package into w over the binary file transfer frames and checks its size and SHA-256 against part.
func (c *Client) DownloadMirrorPart(ctx context.Context, packageID string, part protocol.SessionMovePart, w io.Writer) error {
	sid := c.nextStreamID.Add(1)
	// Frames that find the channel full are dropped by the read loop, which the digest check below reports; the daemon paces its sending so a draining reader keeps up.
	fs := &pendingFileStream{ch: make(chan protocol.FileTransferFrame, 128)}
	c.mu.Lock()
	c.fileStreams[sid] = fs
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.fileStreams, sid)
		c.mu.Unlock()
	}()
	meta, err := json.Marshal(protocol.FileBeginMeta{Path: part.Name, Direction: "download", MirrorPackage: packageID})
	if err != nil {
		return err
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, sid, meta)); err != nil {
		return err
	}
	h := sha256.New()
	var n int64
	for {
		select {
		case frame, ok := <-fs.ch:
			if !ok {
				return errors.New("connection closed during download")
			}
			switch frame.Opcode {
			case protocol.FileOpError:
				return errors.New(string(frame.Payload))
			case protocol.FileOpChunk:
				if n+int64(len(frame.Payload)) > part.Size {
					return fmt.Errorf("mirror part %s is larger than announced", part.Name)
				}
				if _, err := w.Write(frame.Payload); err != nil {
					return err
				}
				h.Write(frame.Payload)
				n += int64(len(frame.Payload))
			case protocol.FileOpEnd:
				if n != part.Size || hex.EncodeToString(h.Sum(nil)) != part.SHA256 {
					return fmt.Errorf("mirror part %s failed its integrity check", part.Name)
				}
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
