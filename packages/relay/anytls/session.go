//go:build !js

package anytls

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	cmdWaste          = 0
	cmdSYN            = 1
	cmdPSH            = 2
	cmdFIN            = 3
	cmdSettings       = 4
	cmdAlert          = 5
	cmdUpdatePadding  = 6
	cmdSYNACK         = 7
	cmdHeartRequest   = 8
	cmdHeartResponse  = 9
	cmdServerSettings = 10
)

const (
	headerSize = 7
	maxPayload = 1<<16 - 1
	// legacyWait is how long a new session waits for the server to say that it speaks version 2. Version 1 never confirms a stream.
	legacyWait = 3 * time.Second
	// controlTimeout bounds a frame that no caller's deadline covers.
	controlTimeout = 10 * time.Second
)

func appendFrame(b []byte, cmd byte, stream uint32, data []byte) []byte {
	b = slices.Grow(b, headerSize+len(data))
	b = append(b, cmd)
	b = binary.BigEndian.AppendUint32(b, stream)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data)))
	return append(b, data...)
}

// session is one authenticated TLS connection. It carries one stream at a time and is used again for the next one, as the protocol asks of a client.
type session struct {
	conn    net.Conn
	pad     *padding
	seq     uint64
	onIdle  func(*session) // the stream ended and the session can take another
	onPad   func(*padding) // the server sent another padding scheme
	done    chan struct{}
	version chan struct{} // closed once the server said it speaks version 2

	writeMu  sync.Mutex
	packet   int
	writeBuf []byte
	padBuf   []byte

	mu        sync.Mutex
	err       error
	stream    *stream
	active    atomic.Pointer[stream]
	lastID    uint32
	v2        bool
	confirmed bool // the server has opened a stream, so it took the password
	idleSince time.Time
}

// newSession signs in on conn and starts reading. The settings go out with the first stream.
func newSession(conn net.Conn, password string, pad *padding, seq uint64, onIdle func(*session), onPad func(*padding)) (*session, error) {
	sum := sha256.Sum256([]byte(password))
	fill := pad.authPadding()
	auth := binary.BigEndian.AppendUint16(sum[:], uint16(fill))
	if _, err := conn.Write(append(auth, make([]byte, fill)...)); err != nil {
		return nil, err
	}
	s := &session{conn: conn, pad: pad, seq: seq, onIdle: onIdle, onPad: onPad, packet: 1, done: make(chan struct{}), version: make(chan struct{})}
	go s.read()
	return s, nil
}

// write sends frames as one packet of the padding schedule.
func (s *session) write(frames []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.writeLocked(frames)
}

func (s *session) writeLocked(frames []byte) error {
	n := s.packet
	s.packet++
	if n >= s.pad.stop {
		if len(frames) == 0 {
			return nil
		}
		if _, err := s.conn.Write(frames); err != nil {
			s.fail(s.explain(err))
			return s.failure()
		}
		return nil
	}
	if err := s.pad.writeSplit(n, frames, &s.padBuf, func(b []byte) error {
		_, err := s.conn.Write(b)
		return err
	}); err != nil {
		s.fail(s.explain(err))
		return s.failure()
	}
	return nil
}

// writeData frames payload into <= (16 KiB - headerSize) PSH frames and sends them.
// Once past the padding schedule, frames for a single Write call (up to 64 KiB of payload per flush)
// are coalesced into one writeBuf and one conn.Write while keeping wire framing identical.
func (s *session) writeData(id uint32, payload []byte) (int, error) {
	const maxChunk = 16<<10 - headerSize
	const maxBatchPayload = 64 << 10
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.packet < s.pad.stop {
		n := min(len(payload), maxChunk)
		need := headerSize + n
		if cap(s.writeBuf) < need {
			s.writeBuf = make([]byte, need)
		} else {
			s.writeBuf = s.writeBuf[:need]
		}
		s.writeBuf[0] = cmdPSH
		binary.BigEndian.PutUint32(s.writeBuf[1:5], id)
		binary.BigEndian.PutUint16(s.writeBuf[5:7], uint16(n))
		copy(s.writeBuf[headerSize:], payload[:n])
		if err := s.writeLocked(s.writeBuf); err != nil {
			return 0, err
		}
		return n, nil
	}
	batch := payload
	if len(batch) > maxBatchPayload {
		batch = batch[:maxBatchPayload]
	}
	frames := (len(batch) + maxChunk - 1) / maxChunk
	need := len(batch) + frames*headerSize
	if cap(s.writeBuf) < need {
		s.writeBuf = make([]byte, need)
	} else {
		s.writeBuf = s.writeBuf[:need]
	}
	off := 0
	for rem := batch; len(rem) > 0; {
		n := min(len(rem), maxChunk)
		s.writeBuf[off] = cmdPSH
		binary.BigEndian.PutUint32(s.writeBuf[off+1:off+5], id)
		binary.BigEndian.PutUint16(s.writeBuf[off+5:off+7], uint16(n))
		copy(s.writeBuf[off+headerSize:], rem[:n])
		off += headerSize + n
		rem = rem[n:]
	}
	s.packet++
	if _, err := s.conn.Write(s.writeBuf[:off]); err != nil {
		s.fail(s.explain(err))
		return 0, s.failure()
	}
	return len(batch), nil
}

// failure is what ended the session first, or nil.
func (s *session) failure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *session) fail(err error) {
	s.mu.Lock()
	if s.err != nil {
		s.mu.Unlock()
		return
	}
	s.err = err
	st := s.stream
	s.stream = nil
	s.active.Store(nil)
	close(s.done)
	s.mu.Unlock()
	_ = s.conn.Close()
	if st != nil {
		st.end(err)
	}
}

var (
	sessionReaderPool = sync.Pool{
		New: func() any {
			return bufio.NewReaderSize(nil, 32<<10)
		},
	}
	sessionFrameBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, maxPayload)
			return &b
		},
	}
)

func (s *session) read() {
	r := sessionReaderPool.Get().(*bufio.Reader)
	r.Reset(s.conn)
	bufPtr := sessionFrameBufPool.Get().(*[]byte)
	buf := *bufPtr
	defer func() {
		r.Reset(nil)
		sessionReaderPool.Put(r)
		sessionFrameBufPool.Put(bufPtr)
	}()
	var header [headerSize]byte
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			s.fail(s.explain(err))
			return
		}
		id := binary.BigEndian.Uint32(header[1:])
		data := buf[:binary.BigEndian.Uint16(header[5:])]
		if _, err := io.ReadFull(r, data); err != nil {
			s.fail(s.explain(err))
			return
		}
		if err := s.handle(header[0], id, data); err != nil {
			s.fail(err)
			return
		}
	}
}

// explain says what a connection closed by the server most likely means: a server closes without a word on a wrong password.
func (s *session) explain(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The end can also show as a reset or a broken pipe, depending on what was still on its way.
	var ne net.Error
	if !s.confirmed && !s.v2 && !(errors.As(err, &ne) && ne.Timeout()) {
		return ErrRefused
	}
	if errors.Is(err, io.EOF) {
		return errors.New("the AnyTLS server closed the connection")
	}
	return err
}

func (s *session) handle(cmd byte, id uint32, data []byte) error {
	switch cmd {
	case cmdPSH:
		// Frames of a stream closed on this side can still arrive.
		if st := s.current(id); st != nil {
			if !st.openedFlag.Load() {
				st.openOnce.Do(func() {
					st.openedFlag.Store(true)
					close(st.opened)
				})
			}
			_, _ = st.feed.Write(data)
		}
	case cmdFIN:
		if st := s.current(id); st != nil {
			st.end(io.EOF)
		}
	case cmdSYNACK:
		st := s.current(id)
		if st == nil {
			return nil
		}
		if len(data) > 0 {
			st.end(&UnreachableError{Reason: printable(data)})
			return nil
		}
		s.mu.Lock()
		s.confirmed = true
		s.mu.Unlock()
		if !st.openedFlag.Load() {
			st.openOnce.Do(func() {
				st.openedFlag.Store(true)
				close(st.opened)
			})
		}
	case cmdHeartRequest:
		var frame [headerSize]byte
		frame[0] = cmdHeartResponse
		binary.BigEndian.PutUint32(frame[1:5], id)
		return s.control(frame[:])
	case cmdAlert:
		return fmt.Errorf("the AnyTLS server refused the connection: %s", printable(data))
	case cmdUpdatePadding:
		if p, err := parsePadding(string(data)); err == nil {
			s.onPad(p)
		}
	case cmdServerSettings:
		for line := range strings.Lines(string(data)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "v="); ok {
				if n, err := strconv.Atoi(v); err == nil && n >= 2 {
					s.mu.Lock()
					if !s.v2 {
						s.v2 = true
						close(s.version)
					}
					s.mu.Unlock()
				}
			}
		}
	}
	// Unknown commands are skipped, waste and heart responses among them.
	return nil
}

func (s *session) control(frame []byte) error {
	timer := time.AfterFunc(controlTimeout, func() { s.fail(errors.New("the AnyTLS server stopped answering")) })
	defer timer.Stop()
	return s.write(frame)
}

// printable keeps text of the server fit for one line of an error.
func printable(data []byte) string {
	text := strings.Join(strings.Fields(strings.ToValidUTF8(string(data[:min(len(data), 300)]), "")), " ")
	return strings.Map(func(r rune) rune {
		if strconv.IsPrint(r) {
			return r
		}
		return -1
	}, text)
}

func (s *session) current(id uint32) *stream {
	if st := s.active.Load(); st != nil && st.id == id {
		return st
	}
	return nil
}

// open starts a stream to address and waits until the server has reached it.
func (s *session) open(ctx context.Context, address string) (net.Conn, error) {
	target, err := socksAddress(address)
	if err != nil {
		return nil, err
	}
	near, feed := net.Pipe()
	s.mu.Lock()
	if s.err != nil {
		s.mu.Unlock()
		return nil, s.err
	}
	s.lastID++
	st := &stream{Conn: near, feed: feed, id: s.lastID, s: s, opened: make(chan struct{}), ended: make(chan struct{})}
	s.stream = st
	s.active.Store(st)
	s.mu.Unlock()

	var frames []byte
	if st.id == 1 {
		settings := "v=2\nclient=kaji/1\npadding-md5=" + s.pad.sum
		frames = appendFrame(frames, cmdSettings, 0, []byte(settings))
	}
	frames = appendFrame(frames, cmdSYN, st.id, nil)
	frames = appendFrame(frames, cmdPSH, st.id, target)
	stop := context.AfterFunc(ctx, func() { s.fail(ctx.Err()) })
	err = s.write(frames)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	legacy := time.NewTimer(legacyWait)
	defer legacy.Stop()
	version, timeout := s.version, legacy.C
	for {
		select {
		case <-version:
			// From here on the server confirms the stream or says why it cannot, so only ctx limits the wait.
			version, timeout = nil, nil
		case <-timeout:
			return st, nil
		case <-st.opened:
			return st, nil
		case <-st.ended:
			err := st.err
			_ = st.Close()
			return nil, err
		case <-ctx.Done():
			// The server owes an answer and gave none, so this session is not used again.
			s.fail(ctx.Err())
			_ = st.Close()
			return nil, ctx.Err()
		}
	}
}

// socksAddress encodes a host:port as SOCKS5 does (RFC 1928, section 5).
func socksAddress(address string) ([]byte, error) {
	host, p, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil {
		return nil, err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap().WithZone("")
		if ip.Is4() {
			a := ip.As4()
			b := make([]byte, 7)
			b[0] = 1
			copy(b[1:5], a[:])
			binary.BigEndian.PutUint16(b[5:7], uint16(port))
			return b, nil
		}
		a := ip.As16()
		b := make([]byte, 19)
		b[0] = 4
		copy(b[1:17], a[:])
		binary.BigEndian.PutUint16(b[17:19], uint16(port))
		return b, nil
	}
	if len(host) == 0 || len(host) > 255 {
		return nil, errors.New("invalid address")
	}
	b := make([]byte, 4+len(host))
	b[0] = 3
	b[1] = byte(len(host))
	copy(b[2:2+len(host)], host)
	binary.BigEndian.PutUint16(b[2+len(host):], uint16(port))
	return b, nil
}

// stream is the net.Conn handed out. Reads come from a pipe the session feeds, which gives them deadlines and makes a slow reader slow the server down.
type stream struct {
	net.Conn // the reading end of the pipe
	feed     net.Conn
	id       uint32
	s        *session

	opened     chan struct{}
	openedFlag atomic.Bool
	openOnce   sync.Once
	ended      chan struct{}
	endedFlag  atomic.Bool
	endOnce    sync.Once
	err        error // set before ended is closed
	once       sync.Once
}

// end stops the reading side: what has arrived was read already, as the pipe holds nothing back.
func (st *stream) end(err error) {
	st.endOnce.Do(func() {
		st.err = err
		st.endedFlag.Store(true)
		close(st.ended)
		_ = st.feed.Close()
	})
}

func (st *stream) Read(b []byte) (int, error) {
	n, err := st.Conn.Read(b)
	if err == io.EOF {
		<-st.ended
		err = st.err
	}
	return n, err
}

func (st *stream) Write(b []byte) (int, error) {
	total := 0
	for len(b) > 0 {
		if st.s.current(st.id) == nil {
			return total, net.ErrClosed
		}
		if st.endedFlag.Load() {
			return total, io.ErrClosedPipe
		}
		n, err := st.s.writeData(st.id, b)
		if err != nil {
			return total, err
		}
		total += n
		b = b[n:]
	}
	return total, nil
}

// Close ends the stream and gives its session back.
func (st *stream) Close() error {
	st.once.Do(func() {
		remote := st.endedFlag.Load()
		s := st.s
		s.mu.Lock()
		mine := s.stream == st
		if mine {
			s.stream = nil
			s.active.Store(nil)
		}
		s.mu.Unlock()
		st.end(net.ErrClosed)
		_ = st.Conn.Close()
		if !mine {
			return
		}
		// A write deadline belongs to the stream, not to the next one.
		_ = s.conn.SetWriteDeadline(time.Time{})
		go func() {
			var frame [headerSize]byte
			frame[0] = cmdFIN
			binary.BigEndian.PutUint32(frame[1:5], st.id)
			if !remote && s.control(frame[:]) != nil {
				return
			}
			s.onIdle(s)
		}()
	})
	return nil
}

func (st *stream) LocalAddr() net.Addr  { return st.s.conn.LocalAddr() }
func (st *stream) RemoteAddr() net.Addr { return st.s.conn.RemoteAddr() }

func (st *stream) SetDeadline(t time.Time) error {
	return errors.Join(st.SetReadDeadline(t), st.SetWriteDeadline(t))
}

func (st *stream) SetWriteDeadline(t time.Time) error {
	if st.s.current(st.id) == nil {
		return net.ErrClosed
	}
	return st.s.conn.SetWriteDeadline(t)
}
