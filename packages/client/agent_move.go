package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Continue an agent on another host ---

// EstimateAgentMove measures what moving an agent to a connected host would carry and reports what blocks it; nothing is sent.
func (c *Client) EstimateAgentMove(ctx context.Context, req protocol.AgentMoveRequest) (protocol.AgentMoveEstimate, error) {
	var out protocol.AgentMoveEstimate
	err := c.Call(ctx, protocol.MsgAgentMoveEstimateReq, req, &out)
	return out, err
}

// StartAgentMove starts moving (or copying) an idle agent to a connected host; progress arrives as agent.move.progress events.
func (c *Client) StartAgentMove(ctx context.Context, req protocol.AgentMoveRequest) (protocol.AgentMoveSnapshot, error) {
	var out protocol.AgentMoveSnapshot
	err := c.Call(ctx, protocol.MsgAgentMoveStartReq, req, &out)
	return out, err
}

// CancelAgentMove cancels a move before the destination starts importing it.
func (c *Client) CancelAgentMove(ctx context.Context, moveID string) error {
	return c.Call(ctx, protocol.MsgAgentMoveCancelReq, protocol.AgentMoveCancelRequest{MoveID: moveID}, nil)
}

// DismissAgentMoveProposal declines the move an agent asked for.
func (c *Client) DismissAgentMoveProposal(ctx context.Context, agentID string) error {
	return c.Call(ctx, protocol.MsgAgentMoveCancelReq, protocol.AgentMoveCancelRequest{AgentID: agentID}, nil)
}

// ListAgentMoves returns the daemon's running and recent moves, newest first.
func (c *Client) ListAgentMoves(ctx context.Context) ([]protocol.AgentMoveSnapshot, error) {
	var out []protocol.AgentMoveSnapshot
	err := c.Call(ctx, protocol.MsgAgentMoveListReq, nil, &out)
	return out, err
}

// UploadMovePart streams one part of an agent move package from r into the daemon's staging area for moveID, calling progress with the part's bytes sent so far after every frame. The daemon checks the part's size and SHA-256 when it ends.
func (c *Client) UploadMovePart(ctx context.Context, moveID string, part protocol.AgentMovePart, r io.Reader, progress func(sent int64)) error {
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
