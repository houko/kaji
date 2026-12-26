//go:build !js

package nettunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// maxQueuedFrames bounds a stream's inbound queue; the receive window bounds its bytes.
const maxQueuedFrames = 4096

// Window-update coalescing thresholds: keep at least 3/4 of stream window and 7/8 of conn window available while cutting control frames by orders of magnitude.
const (
	streamWindowUpdateThreshold = protocol.NetTunnelInitialStreamWindow / 4 // 128 KiB
	connWindowUpdateThreshold   = protocol.NetTunnelInitialConnWindow / 8   // 512 KiB
	smallBufCap                 = 4 * 1024
	writeTimeout                = 30 * time.Second
)

type pooledBuf struct {
	data []byte
	slot *[]byte
}

var (
	smallInboundPool = sync.Pool{
		New: func() any {
			b := make([]byte, smallBufCap)
			return &b
		},
	}
	largeInboundPool = sync.Pool{
		New: func() any {
			b := make([]byte, protocol.NetTunnelMaxDataPayload)
			return &b
		},
	}
	outboundFramePool = sync.Pool{
		New: func() any {
			b := make([]byte, protocol.NetTunnelHeaderBytes+protocol.NetTunnelMaxDataPayload)
			return &b
		},
	}
	inboundQueuePool = sync.Pool{
		New: func() any {
			q := make([]pooledBuf, 0, 64)
			return &q
		},
	}
	coalesceWritePool = sync.Pool{
		New: func() any {
			b := make([]byte, 32*1024)
			return &b
		},
	}
)

func getInboundBuf(n int) pooledBuf {
	if n <= smallBufCap {
		bp := smallInboundPool.Get().(*[]byte)
		return pooledBuf{data: (*bp)[:n], slot: bp}
	}
	if n <= protocol.NetTunnelMaxDataPayload {
		bp := largeInboundPool.Get().(*[]byte)
		return pooledBuf{data: (*bp)[:n], slot: bp}
	}
	return pooledBuf{data: make([]byte, n)}
}

func (b pooledBuf) release() {
	if b.slot == nil {
		return
	}
	if cap(*b.slot) == smallBufCap {
		smallInboundPool.Put(b.slot)
	} else {
		largeInboundPool.Put(b.slot)
	}
}

func getInboundQueue() ([]pooledBuf, *[]pooledBuf) {
	qp := inboundQueuePool.Get().(*[]pooledBuf)
	return (*qp)[:0], qp
}

func putInboundQueue(qp *[]pooledBuf, q []pooledBuf) {
	if qp == nil {
		return
	}
	clear(q)
	if cap(q) <= 512 {
		*qp = q[:0]
		inboundQueuePool.Put(qp)
	}
}

type stream struct {
	id        uint32
	conn      net.Conn
	credit    int64 // bytes we may still send to the client on this stream
	recvAvail int64 // bytes the client may still send before we credit it back
	inMu      sync.Mutex
	inQueue   []pooledBuf
	inQueueP  *[]pooledBuf
	inWake    chan struct{}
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

	writeMu         sync.Mutex
	winBuf          [protocol.NetTunnelHeaderBytes + 4]byte
	writeCancelMu   sync.Mutex
	writeCtx        context.Context
	writeCancel     context.CancelFunc
	writeTimer      *time.Timer
	writeTimerArmed atomic.Bool
	writeGen        atomic.Uint64 // odd while a transport.Write is in flight
	writeWatchGen   uint64
	writeStuckTicks int

	activitySeq atomic.Uint64

	// Single-goroutine reader cache for handle() in run().
	lastStreamID uint32
	lastStream   *stream

	mu                sync.Mutex
	cond              *sync.Cond
	streams           map[uint32]*stream
	connCredit        int64
	connRecvAvail     int64
	pendingConnWindow uint32
	closed            bool
}

// The context is created here, before Serve registers the session, so RevokeOwner or Close can shut it down at any point without racing on ctx/cancel.
func newSession(parent context.Context, opts Options, transport relay.Transport, owner string) *session {
	ctx, cancel := context.WithCancel(parent)
	wctx, wcancel := context.WithCancel(ctx)
	s := &session{
		ctx:           ctx,
		cancel:        cancel,
		opts:          opts,
		transport:     transport,
		owner:         owner,
		writeCtx:      wctx,
		writeCancel:   wcancel,
		streams:       make(map[uint32]*stream),
		connCredit:    protocol.NetTunnelInitialConnWindow,
		connRecvAvail: protocol.NetTunnelInitialConnWindow,
	}
	s.activitySeq.Store(1)
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *session) armWriteWatchdog(d time.Duration) {
	s.writeCancelMu.Lock()
	if s.ctx.Err() == nil && s.writeTimer == nil {
		s.writeWatchGen = s.writeGen.Load()
		s.writeStuckTicks = 0
		s.writeTimer = time.AfterFunc(d, s.onWriteWatchdog)
		s.writeTimerArmed.Store(true)
	}
	s.writeCancelMu.Unlock()
}

func (s *session) onWriteWatchdog() {
	gen := s.writeGen.Load()
	if gen&1 == 0 {
		s.writeCancelMu.Lock()
		s.writeTimer = nil
		s.writeStuckTicks = 0
		s.writeTimerArmed.Store(false)
		s.writeCancelMu.Unlock()
		return
	}
	s.writeCancelMu.Lock()
	if gen != s.writeWatchGen {
		s.writeWatchGen = gen
		s.writeStuckTicks = 1
		if s.ctx.Err() == nil && s.writeTimer != nil {
			s.writeTimer.Reset(writeTimeout / 2)
		}
		s.writeCancelMu.Unlock()
		return
	}
	s.writeStuckTicks++
	if s.writeStuckTicks < 2 {
		if s.ctx.Err() == nil && s.writeTimer != nil {
			s.writeTimer.Reset(writeTimeout / 2)
		}
		s.writeCancelMu.Unlock()
		return
	}
	if s.writeGen.Load() == gen && s.writeCancel != nil {
		s.writeCancel()
	}
	s.writeTimer = nil
	s.writeStuckTicks = 0
	s.writeTimerArmed.Store(false)
	s.writeCancelMu.Unlock()
}

func (s *session) writeRaw(b []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.writeRawLocked(b)
}

func (s *session) writeRawLocked(b []byte) error {
	wctx := s.writeCtx
	if wctx == nil || wctx.Err() != nil {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		s.writeCancelMu.Lock()
		s.writeCtx, s.writeCancel = context.WithCancel(s.ctx)
		wctx = s.writeCtx
		s.writeCancelMu.Unlock()
	}

	s.writeGen.Add(1) // odd: write in flight
	if !s.writeTimerArmed.Load() {
		s.armWriteWatchdog(writeTimeout / 2)
	}
	err := s.transport.Write(wctx, websocket.MessageBinary, b)
	s.writeGen.Add(1) // even: write finished
	if err != nil && wctx.Err() != nil && s.ctx.Err() == nil {
		s.writeCancelMu.Lock()
		s.writeCtx = nil
		s.writeCancel = nil
		s.writeCancelMu.Unlock()
	}
	return err
}

func (s *session) send(f protocol.NetTunnelFrame) error {
	b, err := protocol.EncodeNetTunnelFrame(f)
	if err != nil {
		return err
	}
	return s.writeRaw(b)
}

func (s *session) sendWindowUpdate(streamID, window uint32) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	raw := &s.winBuf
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
	return s.writeRawLocked(raw[:])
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
		s.activitySeq.Add(1)
		s.handle(f)
	}
}

func (s *session) idleWatch() {
	tick := time.NewTicker(s.opts.IdleTimeout / 4)
	defer tick.Stop()
	lastSeq := s.activitySeq.Load()
	lastActive := time.Now()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			if cur := s.activitySeq.Load(); cur != lastSeq {
				lastSeq = cur
				lastActive = time.Now()
			}
			s.mu.Lock()
			idle := len(s.streams) == 0 && time.Since(lastActive) > s.opts.IdleTimeout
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
	s.writeCancelMu.Lock()
	if s.writeTimer != nil {
		s.writeTimer.Stop()
		s.writeTimer = nil
		s.writeTimerArmed.Store(false)
	}
	s.writeCancelMu.Unlock()
	for _, st := range list {
		s.mu.Lock()
		s.closeStreamLocked(st)
		s.mu.Unlock()
	}
	_ = s.transport.Close(websocket.StatusGoingAway, "tunnel closed")
}

// creditConn gives n received bytes that were written out or dropped back to the client's connection window, which all streams share.
func (s *session) creditConn(n int64) {
	if n == 0 {
		return
	}
	var window uint32
	s.mu.Lock()
	s.pendingConnWindow += uint32(n)
	if s.pendingConnWindow >= connWindowUpdateThreshold {
		window = s.pendingConnWindow
		s.pendingConnWindow = 0
		s.connRecvAvail += int64(window)
	}
	s.mu.Unlock()
	if window > 0 {
		_ = s.sendWindowUpdate(0, window)
	}
}

// closeStreamLocked releases a stream's socket and queue and returns how many received bytes it dropped; callers hold s.mu.
func (s *session) closeStreamLocked(st *stream) (dropped int64) {
	if st.done {
		return 0
	}
	st.done = true
	if st.conn != nil {
		_ = st.conn.Close()
	}
	st.inMu.Lock()
	if !st.inClosed {
		st.inClosed = true
		close(st.inWake)
	}
	if st.conn == nil && len(st.inQueue) > 0 {
		for i := range st.inQueue {
			dropped += int64(len(st.inQueue[i].data))
			st.inQueue[i].release()
		}
		putInboundQueue(st.inQueueP, st.inQueue)
		st.inQueue = nil
		st.inQueueP = nil
	}
	st.inMu.Unlock()
	s.cond.Broadcast()
	return dropped
}

// finish removes a stream and optionally tells the client why.
func (s *session) finish(st *stream, reason protocol.NetTunnelCloseReason, msg string, notify bool) {
	s.mu.Lock()
	if s.streams[st.id] == st {
		delete(s.streams, st.id)
	}
	already := st.done
	dropped := s.closeStreamLocked(st)
	s.mu.Unlock()
	s.creditConn(dropped)
	if notify && !already {
		_ = s.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: st.id, Reason: reason, Message: msg})
	}
}

func (s *session) handle(f protocol.NetTunnelFrame) {
	switch f.Type {
	case protocol.NetTunnelOpen:
		s.open(f)
	case protocol.NetTunnelData:
		// Copy payload into a pooled buffer before taking s.mu so large copies never block pumpOut/pumpIn.
		pb := getInboundBuf(len(f.Data))
		copy(pb.data, f.Data)

		n := int64(len(f.Data))
		s.mu.Lock()
		s.connRecvAvail -= n
		st := s.lastStream
		if st == nil || s.lastStreamID != f.StreamID {
			st = s.streams[f.StreamID]
			if st != nil {
				s.lastStreamID = f.StreamID
				s.lastStream = st
			}
		}
		if st == nil || st.done {
			if st == s.lastStream {
				s.lastStream = nil
			}
			s.mu.Unlock()
			pb.release()
			s.creditConn(n)
			return
		}
		st.recvAvail -= n
		overflow := st.recvAvail < 0 || s.connRecvAvail < 0
		s.mu.Unlock()

		if overflow {
			pb.release()
			s.creditConn(n)
			s.finish(st, protocol.NetTunnelCloseFlowControlError, "receive window exceeded", true)
			return
		}
		st.inMu.Lock()
		if st.inClosed {
			st.inMu.Unlock()
			pb.release()
			s.creditConn(n)
			return
		}
		if len(st.inQueue) >= maxQueuedFrames {
			st.inMu.Unlock()
			pb.release()
			s.creditConn(n)
			s.finish(st, protocol.NetTunnelCloseFlowControlError, "receive window exceeded", true)
			return
		}
		wasEmpty := len(st.inQueue) == 0
		st.inQueue = append(st.inQueue, pb)
		if wasEmpty {
			select {
			case st.inWake <- struct{}{}:
			default:
			}
		}
		st.inMu.Unlock()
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
		if st != nil {
			st.inMu.Lock()
			if !st.inClosed {
				st.remoteEOF = true
				st.inClosed = true
				close(st.inWake)
			}
			st.inMu.Unlock()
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
	inQ, inQP := getInboundQueue()
	st := &stream{
		id:        f.StreamID,
		credit:    protocol.NetTunnelInitialStreamWindow,
		recvAvail: protocol.NetTunnelInitialStreamWindow,
		inQueue:   inQ,
		inQueueP:  inQP,
		inWake:    make(chan struct{}, 1),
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
	const maxBatch = 64
	var (
		iovStorage    [maxBatch][]byte
		iov           net.Buffers
		pendingStream uint32
		pendingConn   int64
	)
	coalesceP := coalesceWritePool.Get().(*[]byte)
	coalesceBuf := *coalesceP
	batch, batchP := getInboundQueue()
	defer func() {
		coalesceWritePool.Put(coalesceP)
		putInboundQueue(batchP, batch)
		st.inMu.Lock()
		for i := range st.inQueue {
			pendingConn += int64(len(st.inQueue[i].data))
			st.inQueue[i].release()
		}
		putInboundQueue(st.inQueueP, st.inQueue)
		st.inQueue = nil
		st.inQueueP = nil
		st.inMu.Unlock()
		s.creditConn(pendingConn)
	}()

	for {
		st.inMu.Lock()
		for len(st.inQueue) == 0 && !st.inClosed {
			st.inMu.Unlock()
			_, ok := <-st.inWake
			st.inMu.Lock()
			if !ok && len(st.inQueue) == 0 {
				break
			}
		}
		if len(st.inQueue) == 0 {
			st.inMu.Unlock()
			break
		}
		// Swap our empty local slice with the queued slice in O(1) without copying.
		batch, batchP, st.inQueue, st.inQueueP = st.inQueue, st.inQueueP, batch[:0], batchP
		st.inMu.Unlock()

		var (
			werr  error
			total uint32
		)
		for off := 0; off < len(batch); off += maxBatch {
			chunk := batch[off:min(off+maxBatch, len(batch))]
			if len(chunk) == 1 {
				d := chunk[0].data
				if len(d) > 0 {
					_, werr = st.conn.Write(d)
					total += uint32(len(d))
				}
			} else {
				chunkTotal := 0
				for i := range chunk {
					chunkTotal += len(chunk[i].data)
				}
				if chunkTotal > 0 {
					total += uint32(chunkTotal)
					if chunkTotal <= len(coalesceBuf) {
						pos := 0
						for i := range chunk {
							pos += copy(coalesceBuf[pos:], chunk[i].data)
						}
						_, werr = st.conn.Write(coalesceBuf[:pos])
					} else {
						iovN := 0
						for i := range chunk {
							if d := chunk[i].data; len(d) > 0 {
								iovStorage[iovN] = d
								iovN++
							}
						}
						iov = net.Buffers(iovStorage[:iovN])
						_, werr = iov.WriteTo(st.conn)
						clear(iovStorage[:iovN])
					}
				}
			}
			for i := range chunk {
				chunk[i].release()
				chunk[i] = pooledBuf{}
			}
			if werr != nil {
				pendingConn += int64(total)
				for j := off + len(chunk); j < len(batch); j++ {
					pendingConn += int64(len(batch[j].data))
					batch[j].release()
					batch[j] = pooledBuf{}
				}
				batch = batch[:0]
				s.finish(st, protocol.NetTunnelCloseRemoteClosed, "write failed", true)
				return
			}
		}
		batch = batch[:0]
		if total == 0 {
			continue
		}

		pendingStream += total
		pendingConn += int64(total)
		var sendStream uint32
		if pendingStream >= streamWindowUpdateThreshold {
			sendStream = pendingStream
			pendingStream = 0
		}
		if sendStream > 0 {
			s.mu.Lock()
			st.recvAvail += int64(sendStream)
			s.mu.Unlock()
			_ = s.sendWindowUpdate(st.id, sendStream)
		}
		if sendStream > 0 || pendingConn >= 32*1024 {
			s.creditConn(pendingConn)
			pendingConn = 0
		}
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
	bp := outboundFramePool.Get().(*[]byte)
	defer outboundFramePool.Put(bp)
	frameBuf := *bp
	payloadBuf := frameBuf[protocol.NetTunnelHeaderBytes:]

	for {
		n, err := st.conn.Read(payloadBuf)
		sent := 0
		for sent < n {
			s.mu.Lock()
			for !s.closed && !st.done && (st.credit <= 0 || s.connCredit <= 0) {
				s.cond.Wait()
			}
			if s.closed || st.done {
				s.mu.Unlock()
				return
			}
			chunk := int64(n - sent)
			chunk = min(chunk, st.credit, s.connCredit)
			st.credit -= chunk
			s.connCredit -= chunk
			s.mu.Unlock()

			// Frame directly in-place using the 16 bytes immediately preceding the unsent slice (already transmitted on prior iterations).
			hdrOff := sent
			hdr := frameBuf[hdrOff : hdrOff+protocol.NetTunnelHeaderBytes]
			hdr[0] = protocol.NetTunnelVersion
			hdr[1] = byte(protocol.NetTunnelData)
			hdr[2] = 0
			hdr[3] = 0
			binary.BigEndian.PutUint32(hdr[4:8], st.id)
			binary.BigEndian.PutUint32(hdr[8:12], uint32(chunk))
			hdr[12] = 0
			hdr[13] = 0
			hdr[14] = 0
			hdr[15] = 0

			if serr := s.writeRaw(frameBuf[hdrOff : hdrOff+protocol.NetTunnelHeaderBytes+int(chunk)]); serr != nil {
				s.finish(st, protocol.NetTunnelCloseInternalError, "", false)
				return
			}
			sent += int(chunk)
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
