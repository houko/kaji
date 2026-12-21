//go:build !js

package nettunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// maxQueuedFrames bounds a stream's inbound queue; the receive window bounds its bytes.
const maxQueuedFrames = 4096

type stream struct {
	id        uint32
	conn      net.Conn
	credit    int64 // bytes we may still send to the client on this stream
	recvAvail int64 // bytes the client may still send before we credit it back
	inbound   chan []byte
	inClosed  bool
	localEOF  bool
	remoteEOF bool
	inDrained bool // pumpIn has written everything the client sent before its half-close
	done      bool
}

type session struct {
	opts      Options
	transport relay.Transport
	owner     string

	ctx    context.Context
	cancel context.CancelFunc

	writeMu sync.Mutex

	mu            sync.Mutex
	cond          *sync.Cond
	streams       map[uint32]*stream
	connCredit    int64
	connRecvAvail int64
	lastActivity  time.Time
	closed        bool
}

// The context is created here, before Serve registers the session, so RevokeOwner or Close can shut it down at any point without racing on ctx/cancel.
func newSession(parent context.Context, opts Options, transport relay.Transport, owner string) *session {
	ctx, cancel := context.WithCancel(parent)
	s := &session{
		ctx:           ctx,
		cancel:        cancel,
		opts:          opts,
		transport:     transport,
		owner:         owner,
		streams:       make(map[uint32]*stream),
		connCredit:    protocol.NetTunnelInitialConnWindow,
		connRecvAvail: protocol.NetTunnelInitialConnWindow,
		lastActivity:  time.Now(),
	}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *session) send(f protocol.NetTunnelFrame) error {
	b, err := protocol.EncodeNetTunnelFrame(f)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	return s.transport.Write(wctx, websocket.MessageBinary, b)
}

func (s *session) run() {
	defer s.shutdown()
	go s.idleWatch()
	for {
		mt, data, err := s.transport.Read(s.ctx)
		if err != nil {
			return
		}
		if mt != websocket.MessageBinary {
			continue
		}
		f, err := protocol.DecodeNetTunnelFrame(data)
		if err != nil {
			_ = s.transport.Close(websocket.StatusPolicyViolation, "invalid tunnel frame")
			return
		}
		s.mu.Lock()
		s.lastActivity = time.Now()
		s.mu.Unlock()
		s.handle(f)
	}
}

func (s *session) idleWatch() {
	tick := time.NewTicker(s.opts.IdleTimeout / 4)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			s.mu.Lock()
			idle := len(s.streams) == 0 && time.Since(s.lastActivity) > s.opts.IdleTimeout
			s.mu.Unlock()
			if idle {
				_ = s.transport.Close(websocket.StatusNormalClosure, "tunnel idle")
				s.shutdown()
				return
			}
		}
	}
}

func (s *session) shutdown() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	list := make([]*stream, 0, len(s.streams))
	for _, st := range s.streams {
		list = append(list, st)
	}
	s.streams = make(map[uint32]*stream)
	s.cond.Broadcast()
	s.mu.Unlock()
	s.cancel()
	for _, st := range list {
		s.mu.Lock()
		s.closeStreamLocked(st)
		s.mu.Unlock()
	}
	_ = s.transport.Close(websocket.StatusGoingAway, "tunnel closed")
}

// closeStreamLocked releases a stream's socket and queue; callers hold s.mu.
func (s *session) closeStreamLocked(st *stream) {
	if st.done {
		return
	}
	st.done = true
	if st.conn != nil {
		_ = st.conn.Close()
	}
	if !st.inClosed {
		st.inClosed = true
		close(st.inbound)
	}
	s.cond.Broadcast()
}

// finish removes a stream and optionally tells the client why.
func (s *session) finish(st *stream, reason protocol.NetTunnelCloseReason, msg string, notify bool) {
	s.mu.Lock()
	if s.streams[st.id] == st {
		delete(s.streams, st.id)
	}
	already := st.done
	s.closeStreamLocked(st)
	s.mu.Unlock()
	if notify && !already {
		_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: st.id, Reason: reason, Message: msg})
	}
}

func (s *session) handle(f protocol.NetTunnelFrame) {
	switch f.Type {
	case protocol.NetTunnelOpen:
		s.open(f)
	case protocol.NetTunnelData:
		s.mu.Lock()
		st := s.streams[f.StreamID]
		if st == nil || st.inClosed {
			s.mu.Unlock()
			return
		}
		n := int64(len(f.Data))
		st.recvAvail -= n
		s.connRecvAvail -= n
		overflow := st.recvAvail < 0 || s.connRecvAvail < 0 || len(st.inbound) >= maxQueuedFrames
		if !overflow {
			buf := make([]byte, len(f.Data))
			copy(buf, f.Data)
			st.inbound <- buf
		}
		s.mu.Unlock()
		if overflow {
			s.finish(st, protocol.NetTunnelCloseFlowControlError, "receive window exceeded", true)
		}
	case protocol.NetTunnelWindowUpdate:
		s.mu.Lock()
		if f.StreamID == 0 {
			s.connCredit += int64(f.Window)
		} else if st := s.streams[f.StreamID]; st != nil {
			st.credit += int64(f.Window)
		}
		s.cond.Broadcast()
		s.mu.Unlock()
	case protocol.NetTunnelHalfClose:
		s.mu.Lock()
		st := s.streams[f.StreamID]
		if st != nil && !st.inClosed {
			st.remoteEOF = true
			st.inClosed = true
			close(st.inbound)
		}
		s.mu.Unlock()
	case protocol.NetTunnelClose:
		s.mu.Lock()
		st := s.streams[f.StreamID]
		s.mu.Unlock()
		if st != nil {
			s.finish(st, protocol.NetTunnelCloseNormal, "", false)
		}
	case protocol.NetTunnelPing:
		_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelPong, Data: f.Data})
	}
}

func (s *session) open(f protocol.NetTunnelFrame) {
	s.mu.Lock()
	if _, dup := s.streams[f.StreamID]; dup {
		s.mu.Unlock()
		_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: f.StreamID, Reason: protocol.NetTunnelCloseProtocolError, Message: "stream id already in use"})
		return
	}
	if len(s.streams) >= protocol.NetTunnelMaxConcurrentStreams {
		s.mu.Unlock()
		_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: f.StreamID, Reason: protocol.NetTunnelCloseStreamLimitExceeded, Message: "too many concurrent streams"})
		return
	}
	st := &stream{
		id:        f.StreamID,
		credit:    protocol.NetTunnelInitialStreamWindow,
		recvAvail: protocol.NetTunnelInitialStreamWindow,
		inbound:   make(chan []byte, maxQueuedFrames),
	}
	s.streams[f.StreamID] = st
	s.mu.Unlock()
	go s.connect(st, f.Host, f.Port)
}

func dialReason(err error) protocol.NetTunnelCloseReason {
	var pe *policyError
	if errors.As(err, &pe) {
		if pe.dns {
			return protocol.NetTunnelCloseDNSFailed
		}
		return protocol.NetTunnelClosePolicyDenied
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return protocol.NetTunnelCloseConnectRefused
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return protocol.NetTunnelCloseTimeout
	}
	return protocol.NetTunnelCloseHostUnreachable
}

func (s *session) connect(st *stream, host string, port uint16) {
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.ConnectTimeout)
	addrs, err := resolveDestination(ctx, s.opts.Resolve, host)
	var conn net.Conn
	if err == nil {
		var d net.Dialer
		for _, a := range addrs {
			conn, err = d.DialContext(ctx, "tcp", netip.AddrPortFrom(a, port).String())
			if err == nil {
				break
			}
		}
	}
	cancel()
	if err != nil {
		s.finish(st, dialReason(err), err.Error(), true)
		return
	}
	s.mu.Lock()
	if st.done || s.closed {
		s.mu.Unlock()
		_ = conn.Close()
		return
	}
	st.conn = conn
	s.mu.Unlock()
	if err := s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpened, StreamID: st.id, Window: protocol.NetTunnelInitialStreamWindow}); err != nil {
		s.finish(st, protocol.NetTunnelCloseInternalError, "", false)
		return
	}
	go s.pumpIn(st)
	s.pumpOut(st)
}

// pumpIn writes client data to the TCP socket and returns window credit as it is consumed.
func (s *session) pumpIn(st *stream) {
	for buf := range st.inbound {
		if _, err := st.conn.Write(buf); err != nil {
			s.finish(st, protocol.NetTunnelCloseRemoteClosed, "write failed", true)
			return
		}
		n := uint32(len(buf))
		if n == 0 {
			continue
		}
		s.mu.Lock()
		st.recvAvail += int64(n)
		s.connRecvAvail += int64(n)
		s.mu.Unlock()
		_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: st.id, Window: n})
		_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: 0, Window: n})
	}
	s.mu.Lock()
	remoteEOF, done := st.remoteEOF, st.done
	s.mu.Unlock()
	if done || !remoteEOF {
		return
	}
	if tc, ok := st.conn.(interface{ CloseWrite() error }); ok {
		_ = tc.CloseWrite()
	}
	s.mu.Lock()
	st.inDrained = true
	localEOF := st.localEOF
	s.mu.Unlock()
	if localEOF {
		s.finish(st, protocol.NetTunnelCloseNormal, "", true)
	}
}

// pumpOut reads the TCP socket and sends Data frames within the client's stream and connection windows.
func (s *session) pumpOut(st *stream) {
	buf := make([]byte, protocol.NetTunnelMaxDataPayload)
	for {
		n, err := st.conn.Read(buf)
		data := buf[:n]
		for len(data) > 0 {
			s.mu.Lock()
			for !s.closed && !st.done && (st.credit <= 0 || s.connCredit <= 0) {
				s.cond.Wait()
			}
			if s.closed || st.done {
				s.mu.Unlock()
				return
			}
			chunk := int64(len(data))
			chunk = min(chunk, st.credit, s.connCredit)
			st.credit -= chunk
			s.connCredit -= chunk
			s.mu.Unlock()
			if serr := s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: st.id, Data: data[:chunk]}); serr != nil {
				s.finish(st, protocol.NetTunnelCloseInternalError, "", false)
				return
			}
			data = data[chunk:]
		}
		if err == nil {
			continue
		}
		s.mu.Lock()
		done := st.done
		st.localEOF = true
		drained := st.inDrained
		s.mu.Unlock()
		if done {
			return
		}
		if errors.Is(err, io.EOF) {
			_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelHalfClose, StreamID: st.id})
			if drained {
				s.finish(st, protocol.NetTunnelCloseNormal, "", true)
			}
			return
		}
		s.finish(st, protocol.NetTunnelCloseRemoteClosed, "connection closed: "+strconv.Quote(err.Error()), true)
		return
	}
}
