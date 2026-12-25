package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Continue a session on another host ---

// EstimateSessionMove measures what moving a session to a connected host would carry and reports what blocks it; nothing is sent.
func (c *Client) EstimateSessionMove(ctx context.Context, req protocol.SessionMoveRequest) (protocol.SessionMoveEstimate, error) {
	var out protocol.SessionMoveEstimate
	err := c.Call(ctx, protocol.MsgSessionMoveEstimateReq, req, &out)
	return out, err
}

// StartSessionMove starts moving (or copying) an idle session to a connected host; progress arrives as session.move.progress events.
func (c *Client) StartSessionMove(ctx context.Context, req protocol.SessionMoveRequest) (protocol.SessionMoveSnapshot, error) {
	var out protocol.SessionMoveSnapshot
	err := c.Call(ctx, protocol.MsgSessionMoveStartReq, req, &out)
	return out, err
}

// CancelSessionMove cancels a move before the destination starts importing it.
func (c *Client) CancelSessionMove(ctx context.Context, moveID string) error {
	return c.Call(ctx, protocol.MsgSessionMoveCancelReq, protocol.SessionMoveCancelRequest{MoveID: moveID}, nil)
}

// DismissSessionMoveProposal declines the move a session asked for.
func (c *Client) DismissSessionMoveProposal(ctx context.Context, sessionID string) error {
	return c.Call(ctx, protocol.MsgSessionMoveCancelReq, protocol.SessionMoveCancelRequest{SessionID: sessionID}, nil)
}

// ListSessionMoves returns the daemon's running and recent moves, newest first.
func (c *Client) ListSessionMoves(ctx context.Context) ([]protocol.SessionMoveSnapshot, error) {
	var out []protocol.SessionMoveSnapshot
	err := c.Call(ctx, protocol.MsgSessionMoveListReq, nil, &out)
	return out, err
}

// UploadMovePart streams one part of a session move package from r into the daemon's staging area for moveID, calling progress with the part's bytes sent so far after every frame. The daemon checks the part's size and SHA-256 when it ends.
func (c *Client) UploadMovePart(ctx context.Context, moveID string, part protocol.SessionMovePart, r io.Reader, progress func(sent int64)) error {
	sid := c.nextStreamID.Add(1)
	fs := &pendingFileStream{ch: make(chan protocol.FileTransferFrame, 8)}
	c.mu.Lock()
	c.fileStreams[sid] = fs
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.fileStreams, sid)
		c.mu.Unlock()
	}()
	meta, err := json.Marshal(protocol.FileBeginMeta{Path: part.Name, Size: part.Size, Direction: "upload", MoveID: moveID, SHA256: part.SHA256})
	if err != nil {
		return err
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, sid, meta)); err != nil {
		return err
	}
	rejected := func(frame protocol.FileTransferFrame, ok bool) error {
		if !ok {
			return errors.New("connection closed during upload")
		}
		if frame.Opcode == protocol.FileOpError {
			return errors.New(string(frame.Payload))
		}
		return nil
	}
	buf := make([]byte, protocol.FileTransferChunkSize)
	var sent int64
	for {
		// The daemon answers a rejected begin or chunk at once; stop sending as soon as it does.
		select {
		case frame, ok := <-fs.ch:
			if err := rejected(frame, ok); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			if werr := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpChunk, sid, buf[:n])); werr != nil {
				return werr
			}
			sent += int64(n)
			if progress != nil {
				progress(sent)
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpEnd, sid, nil)); err != nil {
		return err
	}
	select {
	case frame, ok := <-fs.ch:
		return rejected(frame, ok)
	case <-ctx.Done():
		return ctx.Err()
	}
}
