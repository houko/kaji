package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// NetTunnel is the client side of the daemon's network tunnel: one socket that multiplexes TCP streams to hosts reachable from the daemon (for example a dev server on a remote host's localhost).
type NetTunnel struct {
	transport relay.Transport
	ctx       context.Context
	cancel    context.CancelFunc
	writeMu   sync.Mutex

	mu         sync.Mutex
	cond       *sync.Cond
	streams    map[uint32]*TunnelConn
	nextID     uint32
	connCredit int64
	closed     bool
	err        error
}

// OpenNetTunnel requests a ticket on this session and opens a dedicated tunnel socket to the same daemon (through the same dialer, relay or route).
func (c *Client) OpenNetTunnel(ctx context.Context) (*NetTunnel, error) {
	var t protocol.NetTunnelTicket
	if err := c.Call(ctx, protocol.MsgNetTunnelTicketReq, nil, &t); err != nil {
		return nil, err
	}
	var transport relay.Transport
	var err error
	if c.opts.Dialer != nil {
		transport, err = c.opts.Dialer(ctx)
	} else {
		transport, err = DialTransport(ctx, c.opts.URL, c.opts.RelayPublicKey, c.opts.RelayServerID)
	}
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(protocol.TunnelHelloPayload{Ticket: t.Ticket})
	hello, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeTunnelHello, Payload: payload})
	if err := transport.Write(ctx, websocket.MessageText, hello); err != nil {
		_ = transport.Close(websocket.StatusInternalError, "tunnel hello failed")
		return nil, err
	}
	tctx, cancel := context.WithCancel(context.Background())
	nt := &NetTunnel{
		transport:  transport,
		ctx:        tctx,
		cancel:     cancel,
		streams:    make(map[uint32]*TunnelConn),
		connCredit: protocol.NetTunnelInitialConnWindow,
	}
	nt.cond = sync.NewCond(&nt.mu)
	go nt.readLoop()
	return nt, nil
}

func (nt *NetTunnel) send(f protocol.NetTunnelFrame) error {
	b, err := protocol.EncodeNetTunnelFrame(f)
	if err != nil {
		return err
	}
	nt.writeMu.Lock()
	defer nt.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(nt.ctx, 30*time.Second)
	defer cancel()
	return nt.transport.Write(wctx, websocket.MessageBinary, b)
}

// Close closes the tunnel socket and every stream.
func (nt *NetTunnel) Close() error {
	nt.fail(errors.New("tunnel closed"))
	return nil
}

func (nt *NetTunnel) fail(err error) {
	nt.mu.Lock()
	if nt.closed {
		nt.mu.Unlock()
		return
	}
	nt.closed = true
	nt.err = err
	list := make([]*TunnelConn, 0, len(nt.streams))
	for _, s := range nt.streams {
		list = append(list, s)
	}
	nt.streams = make(map[uint32]*TunnelConn)
	for _, s := range list {
		s.terminate(err)
	}
	nt.cond.Broadcast()
	nt.mu.Unlock()
	nt.cancel()
	_ = nt.transport.Close(websocket.StatusNormalClosure, "tunnel closed")
}

func (nt *NetTunnel) readLoop() {
	for {
		mt, data, err := nt.transport.Read(nt.ctx)
		if err != nil {
			nt.fail(fmt.Errorf("tunnel socket closed: %w", err))
			return
		}
		if mt != websocket.MessageBinary {
			continue
		}
		f, err := protocol.DecodeNetTunnelFrame(data)
		if err != nil {
			nt.fail(err)
			return
		}
		nt.mu.Lock()
		s := nt.streams[f.StreamID]
		switch f.Type {
		case protocol.NetTunnelOpened:
			if s != nil {
				s.credit = int64(f.Window)
				s.opened = true
			}
		case protocol.NetTunnelData:
			if s != nil {
				s.buf = append(s.buf, f.Data...)
			}
		case protocol.NetTunnelWindowUpdate:
			if f.StreamID == 0 {
				nt.connCredit += int64(f.Window)
			} else if s != nil {
				s.credit += int64(f.Window)
			}
		case protocol.NetTunnelHalfClose:
			if s != nil {
				s.remoteEOF = true
			}
		case protocol.NetTunnelClose:
			if s != nil {
				delete(nt.streams, f.StreamID)
				if f.Reason == protocol.NetTunnelCloseNormal {
					s.remoteEOF = true
					s.closed = true
				} else {
					msg := f.Message
					if msg == "" {
						msg = fmt.Sprintf("stream closed (reason %d)", f.Reason)
					}
					s.terminate(errors.New(msg))
				}
			}
		case protocol.NetTunnelPing:
			go func(p []byte) { _ = nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelPong, Data: p}) }(append([]byte(nil), f.Data...))
		}
		nt.cond.Broadcast()
		nt.mu.Unlock()
	}
}

// Dial opens a TCP stream to host:port as seen from the daemon.
func (nt *NetTunnel) Dial(ctx context.Context, host string, port int) (net.Conn, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid port %d", port)
	}
	nt.mu.Lock()
	if nt.closed {
		err := nt.err
		nt.mu.Unlock()
		return nil, err
	}
	nt.nextID++
	s := &TunnelConn{nt: nt, id: nt.nextID, host: host, port: port}
	nt.streams[s.id] = s
	nt.mu.Unlock()
	if err := nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpen, StreamID: s.id, Host: host, Port: uint16(port)}); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() {
		nt.mu.Lock()
		nt.cond.Broadcast()
		nt.mu.Unlock()
	})
	defer stop()
	nt.mu.Lock()
	defer nt.mu.Unlock()
	for !s.opened && s.err == nil && ctx.Err() == nil {
		nt.cond.Wait()
	}
	if s.err != nil {
		return nil, s.err
	}
	if !s.opened {
		delete(nt.streams, s.id)
		go func() {
			_ = nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: s.id, Reason: protocol.NetTunnelCloseTimeout})
		}()
		return nil, ctx.Err()
	}
	return s, nil
}

// TunnelConn is one tunneled TCP stream; it implements net.Conn and CloseWrite.
type TunnelConn struct {
	nt        *NetTunnel
	id        uint32
	host      string
	port      int
	opened    bool
	credit    int64
	buf       []byte
	remoteEOF bool
	localEOF  bool
	closed    bool
	err       error
	rDeadline time.Time
	wDeadline time.Time
}

// terminate marks a stream failed; callers hold nt.mu.
func (s *TunnelConn) terminate(err error) {
	if s.err == nil {
		s.err = err
	}
	s.closed = true
}

func (s *TunnelConn) waitLocked(deadline time.Time, ready func() bool) error {
	var timer *time.Timer
	if !deadline.IsZero() {
		d := time.Until(deadline)
		if d <= 0 {
			return os.ErrDeadlineExceeded
		}
		timer = time.AfterFunc(d, func() {
			s.nt.mu.Lock()
			s.nt.cond.Broadcast()
			s.nt.mu.Unlock()
		})
		defer timer.Stop()
	}
	for !ready() {
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return os.ErrDeadlineExceeded
		}
		s.nt.cond.Wait()
	}
	return nil
}

func (s *TunnelConn) Read(p []byte) (int, error) {
	nt := s.nt
	nt.mu.Lock()
	if err := s.waitLocked(s.rDeadline, func() bool { return len(s.buf) > 0 || s.remoteEOF || s.err != nil || nt.closed }); err != nil {
		nt.mu.Unlock()
		return 0, err
	}
	if len(s.buf) == 0 {
		err := s.err
		nt.mu.Unlock()
		if err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	closed := s.closed
	nt.mu.Unlock()
	if !closed && n > 0 {
		_ = nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: s.id, Window: uint32(n)})
		_ = nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: 0, Window: uint32(n)})
	}
	return n, nil
}

func (s *TunnelConn) Write(p []byte) (int, error) {
	nt := s.nt
	written := 0
	for written < len(p) {
		nt.mu.Lock()
		if err := s.waitLocked(s.wDeadline, func() bool {
			return s.err != nil || s.closed || s.localEOF || nt.closed || (s.credit > 0 && nt.connCredit > 0)
		}); err != nil {
			nt.mu.Unlock()
			return written, err
		}
		if s.err != nil || s.closed || s.localEOF || nt.closed {
			err := s.err
			nt.mu.Unlock()
			if err == nil {
				err = net.ErrClosed
			}
			return written, err
		}
		chunk := int64(len(p) - written)
		chunk = min(chunk, s.credit, nt.connCredit, protocol.NetTunnelMaxDataPayload)
		s.credit -= chunk
		nt.connCredit -= chunk
		nt.mu.Unlock()
		if err := nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: s.id, Data: p[written : written+int(chunk)]}); err != nil {
			return written, err
		}
		written += int(chunk)
	}
	return written, nil
}

// CloseWrite half-closes the stream: the daemon sees EOF on its socket and the read side stays open.
func (s *TunnelConn) CloseWrite() error {
	s.nt.mu.Lock()
	if s.localEOF || s.closed {
		s.nt.mu.Unlock()
		return nil
	}
	s.localEOF = true
	s.nt.mu.Unlock()
	return s.nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelHalfClose, StreamID: s.id})
}

func (s *TunnelConn) Close() error {
	nt := s.nt
	nt.mu.Lock()
	wasClosed := s.closed
	s.closed = true
	if s.err == nil {
		s.err = net.ErrClosed
	}
	delete(nt.streams, s.id)
	nt.cond.Broadcast()
	nt.mu.Unlock()
	if wasClosed {
		return nil
	}
	return nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: s.id, Reason: protocol.NetTunnelCloseNormal})
}

type tunnelAddr string

func (a tunnelAddr) Network() string { return "kaji-tunnel" }
func (a tunnelAddr) String() string  { return string(a) }

func (s *TunnelConn) LocalAddr() net.Addr { return tunnelAddr("local") }
func (s *TunnelConn) RemoteAddr() net.Addr {
	return tunnelAddr(net.JoinHostPort(s.host, fmt.Sprint(s.port)))
}

func (s *TunnelConn) SetDeadline(t time.Time) error {
	_ = s.SetReadDeadline(t)
	return s.SetWriteDeadline(t)
}

func (s *TunnelConn) SetReadDeadline(t time.Time) error {
	s.nt.mu.Lock()
	s.rDeadline = t
	s.nt.cond.Broadcast()
	s.nt.mu.Unlock()
	return nil
}

func (s *TunnelConn) SetWriteDeadline(t time.Time) error {
	s.nt.mu.Lock()
	s.wDeadline = t
	s.nt.cond.Broadcast()
	s.nt.mu.Unlock()
	return nil
}
