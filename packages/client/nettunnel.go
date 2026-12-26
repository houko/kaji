package client

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Window-update coalescing thresholds match the daemon side: keep at least 3/4 of the stream window and 7/8 of the connection window open while eliminating per-Read control frame storms.
const (
	clientStreamWindowUpdateThreshold = protocol.NetTunnelInitialStreamWindow / 4 // 128 KiB
	clientConnWindowUpdateThreshold   = protocol.NetTunnelInitialConnWindow / 8   // 512 KiB
	clientTunnelWriteTimeout          = 30 * time.Second
)

var (
	clientTunnelFramePool = sync.Pool{
		New: func() any {
			b := make([]byte, protocol.NetTunnelHeaderBytes+protocol.NetTunnelMaxDataPayload)
			return &b
		},
	}
	clientChunkRingPool = sync.Pool{
		New: func() any {
			q := make([][]byte, 64)
			return &q
		},
	}
)

// NetTunnel is the client side of the daemon's network tunnel: one socket that multiplexes TCP streams to hosts reachable from the daemon (for example a dev server on a remote host's localhost).
type NetTunnel struct {
	transport relay.Transport
	ctx       context.Context
	cancel    context.CancelFunc

	writeMu         sync.Mutex
	winBuf          [protocol.NetTunnelHeaderBytes + 4]byte
	writeCancelMu   sync.Mutex
	writeCtx        context.Context
	writeCancel     context.CancelFunc
	writeTimer      *time.Timer
	writeTimerArmed atomic.Bool
	writeGen        atomic.Uint64 // odd while transport.Write is in flight
	writeWatchGen   uint64
	writeStuckTicks int

	// Single-goroutine reader cache in readLoop().
	lastStreamID uint32
	lastStream   *TunnelConn

	mu             sync.Mutex
	cond           *sync.Cond
	waiters        int
	streams        map[uint32]*TunnelConn
	nextID         uint32
	connCredit     int64
	pendingConnWin uint32
	closed         bool
	err            error
}

// OpenNetTunnel requests a ticket on this session and opens a dedicated tunnel socket to the same daemon (through the same dialer or route).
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
		transport, err = DialTransport(ctx, c.opts.URL)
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
	return newNetTunnel(transport), nil
}

func newNetTunnel(transport relay.Transport) *NetTunnel {
	tctx, cancel := context.WithCancel(context.Background())
	wctx, wcancel := context.WithCancel(tctx)
	nt := &NetTunnel{
		transport:   transport,
		ctx:         tctx,
		cancel:      cancel,
		writeCtx:    wctx,
		writeCancel: wcancel,
		streams:     make(map[uint32]*TunnelConn),
		connCredit:  protocol.NetTunnelInitialConnWindow,
	}
	nt.cond = sync.NewCond(&nt.mu)
	go nt.readLoop()
	return nt
}

func (nt *NetTunnel) armWriteWatchdog(d time.Duration) {
	nt.writeCancelMu.Lock()
	if nt.ctx.Err() == nil && nt.writeTimer == nil {
		nt.writeWatchGen = nt.writeGen.Load()
		nt.writeStuckTicks = 0
		nt.writeTimer = time.AfterFunc(d, nt.onWriteWatchdog)
		nt.writeTimerArmed.Store(true)
	}
	nt.writeCancelMu.Unlock()
}

func (nt *NetTunnel) onWriteWatchdog() {
	gen := nt.writeGen.Load()
	if gen&1 == 0 {
		nt.writeCancelMu.Lock()
		nt.writeTimer = nil
		nt.writeStuckTicks = 0
		nt.writeTimerArmed.Store(false)
		nt.writeCancelMu.Unlock()
		return
	}
	nt.writeCancelMu.Lock()
	if gen != nt.writeWatchGen {
		nt.writeWatchGen = gen
		nt.writeStuckTicks = 1
		if nt.ctx.Err() == nil && nt.writeTimer != nil {
			nt.writeTimer.Reset(clientTunnelWriteTimeout / 2)
		}
		nt.writeCancelMu.Unlock()
		return
	}
	nt.writeStuckTicks++
	if nt.writeStuckTicks < 2 {
		if nt.ctx.Err() == nil && nt.writeTimer != nil {
			nt.writeTimer.Reset(clientTunnelWriteTimeout / 2)
		}
		nt.writeCancelMu.Unlock()
		return
	}
	if nt.writeGen.Load() == gen && nt.writeCancel != nil {
		nt.writeCancel()
	}
	nt.writeTimer = nil
	nt.writeStuckTicks = 0
	nt.writeTimerArmed.Store(false)
	nt.writeCancelMu.Unlock()
}

func (nt *NetTunnel) writeRaw(b []byte) error {
	nt.writeMu.Lock()
	defer nt.writeMu.Unlock()
	return nt.writeRawLocked(b)
}

func (nt *NetTunnel) writeRawLocked(b []byte) error {
	wctx := nt.writeCtx
	if wctx == nil || wctx.Err() != nil {
		if nt.ctx.Err() != nil {
			return nt.ctx.Err()
		}
		nt.writeCancelMu.Lock()
		nt.writeCtx, nt.writeCancel = context.WithCancel(nt.ctx)
		wctx = nt.writeCtx
		nt.writeCancelMu.Unlock()
	}

	nt.writeGen.Add(1) // odd: write in flight
	if !nt.writeTimerArmed.Load() {
		nt.armWriteWatchdog(clientTunnelWriteTimeout / 2)
	}
	err := nt.transport.Write(wctx, websocket.MessageBinary, b)
	nt.writeGen.Add(1) // even: write finished
	if err != nil && wctx.Err() != nil && nt.ctx.Err() == nil {
		nt.writeCancelMu.Lock()
		if nt.writeCtx == wctx {
			nt.writeCtx = nil
			nt.writeCancel = nil
		}
		nt.writeCancelMu.Unlock()
	}
	return err
}

func (nt *NetTunnel) send(f protocol.NetTunnelFrame) error {
	b, err := protocol.EncodeNetTunnelFrame(f)
	if err != nil {
		return err
	}
	return nt.writeRaw(b)
}

func (nt *NetTunnel) sendData(streamID uint32, payload []byte) error {
	if streamID == 0 || len(payload) > protocol.NetTunnelMaxDataPayload {
		return nt.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: streamID, Data: payload})
	}
	bp := clientTunnelFramePool.Get().(*[]byte)
	buf := *bp
	buf[0] = protocol.NetTunnelVersion
	buf[1] = byte(protocol.NetTunnelData)
	buf[2] = 0
	buf[3] = 0
	binary.BigEndian.PutUint32(buf[4:8], streamID)
	binary.BigEndian.PutUint32(buf[8:12], uint32(len(payload)))
	buf[12] = 0
	buf[13] = 0
	buf[14] = 0
	buf[15] = 0
	copy(buf[protocol.NetTunnelHeaderBytes:], payload)
	err := nt.writeRaw(buf[:protocol.NetTunnelHeaderBytes+len(payload)])
	clientTunnelFramePool.Put(bp)
	return err
}

func (nt *NetTunnel) sendWindowUpdate(streamID, window uint32) error {
	nt.writeMu.Lock()
	defer nt.writeMu.Unlock()
	raw := &nt.winBuf
	raw[0] = protocol.NetTunnelVersion
	raw[1] = byte(protocol.NetTunnelWindowUpdate)
	raw[2] = 0
	raw[3] = 0
	binary.BigEndian.PutUint32(raw[4:8], streamID)
	binary.BigEndian.PutUint32(raw[8:12], 4)
	raw[12] = 0
	raw[13] = 0
	raw[14] = 0
	raw[15] = 0
	binary.BigEndian.PutUint32(raw[16:20], window)
	return nt.writeRawLocked(raw[:])
}

// Close closes the tunnel socket and every stream.
func (nt *NetTunnel) Close() error {
	nt.fail(errors.New("tunnel closed"))
	return nil
}

// Done is closed once the tunnel closed, from either side.
func (nt *NetTunnel) Done() <-chan struct{} { return nt.ctx.Done() }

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
	nt.writeCancelMu.Lock()
	if nt.writeTimer != nil {
		nt.writeTimer.Stop()
		nt.writeTimer = nil
		nt.writeTimerArmed.Store(false)
	}
	nt.writeCancelMu.Unlock()
	_ = nt.transport.Close(websocket.StatusNormalClosure, "tunnel closed")
}

func (nt *NetTunnel) lookupStreamLocked(streamID uint32) *TunnelConn {
	if s := nt.lastStream; s != nil && nt.lastStreamID == streamID && !s.closed {
		return s
	}
	s := nt.streams[streamID]
	if s != nil {
		nt.lastStreamID = streamID
		nt.lastStream = s
	} else if nt.lastStreamID == streamID {
		nt.lastStream = nil
	}
	return s
}

// dropLocked gives n received bytes that no stream takes back to the connection's window, which all streams share; callers hold nt.mu. The update is sent apart, so that the read loop never waits for a write.
func (nt *NetTunnel) dropLocked(n int) {
	nt.pendingConnWin += uint32(n)
	if nt.pendingConnWin < clientConnWindowUpdateThreshold {
		return
	}
	window := nt.pendingConnWin
	nt.pendingConnWin = 0
	go func() { _ = nt.sendWindowUpdate(0, window) }()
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
		// Fast path for the two hot frame types (DATA and WINDOW_UPDATE) without DecodeNetTunnelFrame overhead.
		if len(data) >= protocol.NetTunnelHeaderBytes && data[0] == protocol.NetTunnelVersion &&
			binary.BigEndian.Uint32(data[12:16]) == 0 {
			ft := protocol.NetTunnelFrameType(data[1])
			payloadLen := binary.BigEndian.Uint32(data[8:12])
			if int(payloadLen) == len(data)-protocol.NetTunnelHeaderBytes {
				streamID := binary.BigEndian.Uint32(data[4:8])
				if ft == protocol.NetTunnelData && streamID != 0 && payloadLen <= protocol.NetTunnelMaxDataPayload {
					nt.mu.Lock()
					if s := nt.lookupStreamLocked(streamID); s == nil {
						nt.dropLocked(int(payloadLen))
					} else if payloadLen > 0 {
						s.pushChunkLocked(data[protocol.NetTunnelHeaderBytes:])
					}
					if nt.waiters > 0 {
						nt.cond.Broadcast()
					}
					nt.mu.Unlock()
					continue
				}
				if ft == protocol.NetTunnelWindowUpdate && payloadLen == 4 {
					win := binary.BigEndian.Uint32(data[16:20])
					if win > 0 {
						nt.mu.Lock()
						if streamID == 0 {
							nt.connCredit += int64(win)
						} else if s := nt.lookupStreamLocked(streamID); s != nil {
							s.credit += int64(win)
						}
						if nt.waiters > 0 {
							nt.cond.Broadcast()
						}
						nt.mu.Unlock()
						continue
					}
				}
			}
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
			if s == nil {
				nt.dropLocked(len(f.Data))
			} else if len(f.Data) > 0 {
				s.pushChunkLocked(f.Data)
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
		if nt.waiters > 0 {
			nt.cond.Broadcast()
		}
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
		nt.waiters++
		nt.cond.Wait()
		nt.waiters--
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
	nt               *NetTunnel
	id               uint32
	host             string
	port             int
	opened           bool
	credit           int64
	chunks           [][]byte
	chunksPoolSlot   *[][]byte
	head             int
	tail             int
	chunkLen         int
	headOff          int
	unread           int
	pendingStreamWin uint32
	remoteEOF        bool
	localEOF         bool
	closed           bool
	err              error
	rDeadline        time.Time
	wDeadline        time.Time
}

// pushChunkLocked enqueues a received payload slice without copying or reallocating a linear buffer; callers hold nt.mu.
func (s *TunnelConn) pushChunkLocked(data []byte) {
	if s.chunkLen == len(s.chunks) {
		var nb [][]byte
		if len(s.chunks) == 0 {
			qp := clientChunkRingPool.Get().(*[][]byte)
			nb = *qp
			s.chunksPoolSlot = qp
		} else {
			nb = make([][]byte, len(s.chunks)*2)
			if s.chunkLen > 0 {
				first := copy(nb, s.chunks[s.head:])
				if first < s.chunkLen {
					copy(nb[first:], s.chunks[:s.tail])
				}
			}
			if s.chunksPoolSlot != nil {
				clear(*s.chunksPoolSlot)
				clientChunkRingPool.Put(s.chunksPoolSlot)
				s.chunksPoolSlot = nil
			}
		}
		s.chunks = nb
		s.head = 0
		s.tail = s.chunkLen
	}
	s.chunks[s.tail] = data
	s.tail++
	if s.tail == len(s.chunks) {
		s.tail = 0
	}
	s.chunkLen++
	s.unread += len(data)
}

// terminate marks a stream failed; callers hold nt.mu.
func (s *TunnelConn) terminate(err error) {
	if s.err == nil {
		s.err = err
	}
	s.closed = true
}

func (s *TunnelConn) waitReadLocked() error {
	deadline := s.rDeadline
	if !deadline.IsZero() {
		d := time.Until(deadline)
		if d <= 0 {
			return os.ErrDeadlineExceeded
		}
		timer := time.AfterFunc(d, func() {
			s.nt.mu.Lock()
			s.nt.cond.Broadcast()
			s.nt.mu.Unlock()
		})
		defer timer.Stop()
	}
	nt := s.nt
	for s.unread == 0 && !s.remoteEOF && s.err == nil && !nt.closed {
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return os.ErrDeadlineExceeded
		}
		nt.waiters++
		nt.cond.Wait()
		nt.waiters--
	}
	return nil
}

func (s *TunnelConn) waitWriteLocked() error {
	deadline := s.wDeadline
	if !deadline.IsZero() {
		d := time.Until(deadline)
		if d <= 0 {
			return os.ErrDeadlineExceeded
		}
		timer := time.AfterFunc(d, func() {
			s.nt.mu.Lock()
			s.nt.cond.Broadcast()
			s.nt.mu.Unlock()
		})
		defer timer.Stop()
	}
	nt := s.nt
	for s.err == nil && !s.closed && !s.localEOF && !nt.closed && (s.credit <= 0 || nt.connCredit <= 0) {
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return os.ErrDeadlineExceeded
		}
		nt.waiters++
		nt.cond.Wait()
		nt.waiters--
	}
	return nil
}

func (s *TunnelConn) Read(p []byte) (int, error) {
	nt := s.nt
	nt.mu.Lock()
	if !s.rDeadline.IsZero() || (s.unread == 0 && !s.remoteEOF && s.err == nil && !nt.closed) {
		if err := s.waitReadLocked(); err != nil {
			nt.mu.Unlock()
			return 0, err
		}
	}
	if s.unread == 0 {
		err := s.err
		nt.mu.Unlock()
		if err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && s.chunkLen > 0 {
		cur := s.chunks[s.head]
		copied := copy(p[n:], cur[s.headOff:])
		n += copied
		s.headOff += copied
		if s.headOff == len(cur) {
			s.chunks[s.head] = nil
			s.head++
			if s.head == len(s.chunks) {
				s.head = 0
			}
			s.chunkLen--
			s.headOff = 0
		}
	}
	s.unread -= n
	var sendStream, sendConn uint32
	if n > 0 {
		if !s.closed {
			s.pendingStreamWin += uint32(n)
			if s.pendingStreamWin >= clientStreamWindowUpdateThreshold {
				sendStream = s.pendingStreamWin
				s.pendingStreamWin = 0
			}
		}
		// Also for what is read after the daemon closed the stream, since the connection's window outlives it.
		nt.pendingConnWin += uint32(n)
		if nt.pendingConnWin >= clientConnWindowUpdateThreshold {
			sendConn = nt.pendingConnWin
			nt.pendingConnWin = 0
		}
	}
	nt.mu.Unlock()
	if sendStream > 0 {
		_ = nt.sendWindowUpdate(s.id, sendStream)
	}
	if sendConn > 0 {
		_ = nt.sendWindowUpdate(0, sendConn)
	}
	return n, nil
}

func (s *TunnelConn) Write(p []byte) (int, error) {
	nt := s.nt
	written := 0
	for written < len(p) {
		nt.mu.Lock()
		if !s.wDeadline.IsZero() || (s.err == nil && !s.closed && !s.localEOF && !nt.closed && (s.credit <= 0 || nt.connCredit <= 0)) {
			if err := s.waitWriteLocked(); err != nil {
				nt.mu.Unlock()
				return written, err
			}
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
		if err := nt.sendData(s.id, p[written:written+int(chunk)]); err != nil {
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
	var sendConn uint32
	if s.unread > 0 {
		nt.pendingConnWin += uint32(s.unread)
		if nt.pendingConnWin >= clientConnWindowUpdateThreshold {
			sendConn = nt.pendingConnWin
			nt.pendingConnWin = 0
		}
	}
	clear(s.chunks)
	if s.chunksPoolSlot != nil {
		clientChunkRingPool.Put(s.chunksPoolSlot)
		s.chunksPoolSlot = nil
	}
	s.chunks = nil
	s.head, s.tail, s.chunkLen, s.headOff, s.unread = 0, 0, 0, 0, 0
	delete(nt.streams, s.id)
	if nt.lastStream == s {
		nt.lastStream = nil
	}
	nt.cond.Broadcast()
	nt.mu.Unlock()
	if sendConn > 0 {
		_ = nt.sendWindowUpdate(0, sendConn)
	}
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

// Forward carries every connection ln accepts over a stream that dial opens, until ctx ends, which closes ln and the connections too. failed is told why a stream did not open; its connection is closed.
func Forward(ctx context.Context, ln net.Listener, dial func(context.Context) (net.Conn, error), failed func(error)) error {
	defer context.AfterFunc(ctx, func() { _ = ln.Close() })()
	for {
		local, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go forwardConn(ctx, local, dial, failed)
	}
}

func forwardConn(ctx context.Context, local net.Conn, dial func(context.Context) (net.Conn, error), failed func(error)) {
	defer local.Close()
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	remote, err := dial(dctx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			failed(err)
		}
		return
	}
	defer remote.Close()
	defer context.AfterFunc(ctx, func() {
		_ = local.Close()
		_ = remote.Close()
	})()
	done := make(chan struct{})
	go func() {
		forwardHalf(remote, local)
		close(done)
	}()
	forwardHalf(local, remote)
	<-done
}

// forwardHalf copies src to dst and passes the end of src on, as either side may still send after the other finished. A failure ends both directions.
func forwardHalf(dst, src net.Conn) {
	if _, err := io.Copy(dst, src); err == nil {
		if cw, ok := dst.(interface{ CloseWrite() error }); ok && cw.CloseWrite() == nil {
			return
		}
	}
	_ = dst.Close()
	_ = src.Close()
}
