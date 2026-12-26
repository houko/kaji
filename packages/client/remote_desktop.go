package client

import (
	"context"
	"sync"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteDesktopStatus reports whether the daemon's machine can be controlled, its grants, displays and who controls it now.
func (c *Client) RemoteDesktopStatus(ctx context.Context) (protocol.RemoteDesktopStatus, error) {
	var out protocol.RemoteDesktopStatus
	err := c.Call(ctx, protocol.MsgRemoteDesktopStatusReq, nil, &out)
	return out, err
}

// RequestRemoteDesktopPermissions asks the daemon machine's OS for a grant, or for every missing one when grant is empty; the prompts and the settings appear on that machine's screen.
func (c *Client) RequestRemoteDesktopPermissions(ctx context.Context, grant string) (protocol.RemoteDesktopStatus, error) {
	var out protocol.RemoteDesktopStatus
	err := c.Call(ctx, protocol.MsgRemoteDesktopPermissionsReq, protocol.RemoteDesktopPermissionsRequest{Grant: grant}, &out)
	return out, err
}

// RemoteDesktopStream is a running view of one of the daemon machine's displays.
type RemoteDesktopStream struct {
	c      *Client
	ID     uint32
	Info   protocol.RemoteDesktopStartResponse
	frames chan protocol.RemoteDesktopFrame

	mu     sync.Mutex
	ended  bool
	reason string
}

// StartRemoteDesktop starts streaming a display; req.StreamID is chosen here. Read frames from Frames, apply each and Ack it: the daemon sends at most two frames ahead of the last ack.
func (c *Client) StartRemoteDesktop(ctx context.Context, req protocol.RemoteDesktopStartRequest) (*RemoteDesktopStream, error) {
	req.StreamID = c.nextStreamID.Add(1)
	// Frames may arrive before the reply, so the stream is registered first; window frames never fill this buffer.
	s := &RemoteDesktopStream{c: c, ID: req.StreamID, frames: make(chan protocol.RemoteDesktopFrame, 8)}
	c.mu.Lock()
	if c.rdStreams == nil {
		c.rdStreams = map[uint32]*RemoteDesktopStream{}
	}
	c.rdStreams[s.ID] = s
	c.mu.Unlock()
	if err := c.Call(ctx, protocol.MsgRemoteDesktopStartReq, req, &s.Info); err != nil {
		c.endRemoteDesktop(s.ID, err.Error())
		return nil, err
	}
	return s, nil
}

// Frames delivers the stream's frames in order and closes when the stream ends; Reason then says why.
func (s *RemoteDesktopStream) Frames() <-chan protocol.RemoteDesktopFrame { return s.frames }

// RemoteDesktopConnectionLost is the reason of a stream whose connection went, rather than one that was ended.
const RemoteDesktopConnectionLost = "the connection to the computer was lost"

// Reason is why the stream ended, empty while it runs or when this side stopped it.
func (s *RemoteDesktopStream) Reason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason
}

// Ack tells the daemon frame seq was applied, letting it send more.
func (s *RemoteDesktopStream) Ack(ctx context.Context, seq uint64) error {
	return s.c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeRemoteDesktopAck(s.ID, seq))
}

// Input sends a pointer or keyboard input without waiting; the daemon applies inputs in the order sent and reports a failure in a later frame's InputError.
func (s *RemoteDesktopStream) Input(ctx context.Context, in protocol.RemoteDesktopInput) error {
	in.StreamID = s.ID
	return s.c.Notify(ctx, protocol.MsgRemoteDesktopInput, in)
}

// Stop ends the stream.
func (s *RemoteDesktopStream) Stop(ctx context.Context) error {
	defer s.c.endRemoteDesktop(s.ID, "")
	return s.c.Call(ctx, protocol.MsgRemoteDesktopStopReq, protocol.RemoteDesktopStopRequest{StreamID: s.ID}, nil)
}

// StopAllRemoteDesktop ends every client's remote desktop stream on the daemon's machine.
func (c *Client) StopAllRemoteDesktop(ctx context.Context) error {
	return c.Call(ctx, protocol.MsgRemoteDesktopStopReq, protocol.RemoteDesktopStopRequest{All: true}, nil)
}

func (s *RemoteDesktopStream) end(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.ended, s.reason = true, reason
	close(s.frames)
}

func (s *RemoteDesktopStream) deliver(f protocol.RemoteDesktopFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	select {
	case s.frames <- f:
	default:
		// The reader stopped acking yet the daemon sent past its window; a dropped dirty frame would corrupt the picture, so end instead.
		s.ended, s.reason = true, "frames arrived faster than they were read"
		close(s.frames)
	}
}

func (c *Client) endRemoteDesktop(id uint32, reason string) {
	c.mu.Lock()
	s := c.rdStreams[id]
	delete(c.rdStreams, id)
	c.mu.Unlock()
	if s != nil {
		s.end(reason)
	}
}

// endAllRemoteDesktopLocked ends every stream when the connection goes; c.mu is held.
func (c *Client) endAllRemoteDesktopLocked(reason string) {
	for id, s := range c.rdStreams {
		s.end(reason)
		delete(c.rdStreams, id)
	}
}

func (c *Client) dispatchRemoteDesktop(raw []byte) {
	if protocol.RemoteDesktopOpcode(raw[0]) == protocol.RemoteDesktopOpFrame {
		f, err := protocol.DecodeRemoteDesktopFrame(raw)
		if err != nil {
			return
		}
		c.mu.RLock()
		s := c.rdStreams[f.StreamID]
		c.mu.RUnlock()
		if s != nil {
			s.deliver(f)
		}
		return
	}
	op, id, _, reason, err := protocol.DecodeRemoteDesktopControl(raw)
	if err == nil && op == protocol.RemoteDesktopOpEnd {
		if reason == "" {
			reason = "the remote desktop stream ended"
		}
		c.endRemoteDesktop(id, reason)
	}
}
