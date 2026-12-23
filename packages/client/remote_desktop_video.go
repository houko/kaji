package client

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// RemoteDesktopVideo is the byte stream of an nsgo-remote session with the daemon's machine, on a socket of its own.
type RemoteDesktopVideo struct {
	io.ReadWriteCloser
	stream *RemoteDesktopStream
}

// OpenRemoteDesktopVideo opens a hardware-encoded remote desktop session, for an nsgo-remote client to speak on. The socket goes the way this session's does, so it is as private.
func (c *Client) OpenRemoteDesktopVideo(ctx context.Context) (*RemoteDesktopVideo, error) {
	id := c.nextStreamID.Add(1)
	// Listed as every stream, to hear why the daemon ends it.
	s := &RemoteDesktopStream{c: c, ID: id, frames: make(chan protocol.RemoteDesktopFrame)}
	c.mu.Lock()
	if c.rdStreams == nil {
		c.rdStreams = map[uint32]*RemoteDesktopStream{}
	}
	c.rdStreams[id] = s
	c.mu.Unlock()
	transport, err := c.dialRemoteDesktopVideo(ctx, id)
	if err != nil {
		c.endRemoteDesktop(id, err.Error())
		return nil, err
	}
	return &RemoteDesktopVideo{ReadWriteCloser: relay.NewStream(transport), stream: s}, nil
}

func (c *Client) dialRemoteDesktopVideo(ctx context.Context, id uint32) (relay.Transport, error) {
	var t protocol.RemoteDesktopVideoTicket
	if err := c.Call(ctx, protocol.MsgRemoteDesktopVideoReq, protocol.RemoteDesktopVideoRequest{StreamID: id}, &t); err != nil {
		return nil, err
	}
	dial := c.opts.Dialer
	if dial == nil {
		dial = func(ctx context.Context) (relay.Transport, error) { return DialTransport(ctx, c.opts.URL) }
	}
	transport, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(protocol.RemoteDesktopVideoHello{Ticket: t.Ticket})
	if err != nil {
		return nil, err
	}
	hello, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeRemoteDesktopVideoHello, Payload: payload})
	if err != nil {
		return nil, err
	}
	if err := transport.Write(ctx, websocket.MessageText, hello); err != nil {
		_ = transport.Close(websocket.StatusInternalError, "remote desktop hello failed")
		return nil, err
	}
	return transport, nil
}

// videoReasonWait is how long a closed session still listens for why the daemon ended it.
const videoReasonWait = 5 * time.Second

// Close ends the session.
func (v *RemoteDesktopVideo) Close() error {
	time.AfterFunc(videoReasonWait, func() { v.stream.c.endRemoteDesktop(v.stream.ID, "") })
	return v.ReadWriteCloser.Close()
}

// Reason is why the daemon ended the session, waiting up to wait for word of it, since the session's own socket closes first; empty when it gave none.
func (v *RemoteDesktopVideo) Reason(wait time.Duration) string {
	select {
	case <-v.stream.frames:
	case <-time.After(wait):
	}
	return v.stream.Reason()
}
