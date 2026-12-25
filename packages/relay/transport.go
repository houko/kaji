package relay

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/coder/websocket"
)

const (
	// MaxRecordChunkSize keeps every Noise AEAD ciphertext well under the 65535-byte Noise limit.
	MaxRecordChunkSize      = 56 * 1024
	recordFlagFirst         = 0x01
	recordFlagFinal         = 0x02
	secureReadRawInitCap    = MaxRecordChunkSize + 64
	maxRetainedTransportBuf = 256 * 1024
	rawReadPoolInitCap      = 8 * 1024
	rawReadPoolMaxCap       = 64 * 1024
)

var rawReadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, rawReadPoolInitCap)
		return &b
	},
}

func readWSMessageTo(ctx context.Context, conn *websocket.Conn, buf []byte, initCap int) (websocket.MessageType, []byte, error) {
	typ, r, err := conn.Reader(ctx)
	if err != nil {
		return 0, buf, err
	}
	if arrived, ok := ctx.Value(readProgressKey{}).(func()); ok {
		r = progressReader{r, arrived}
	}
	if cap(buf) < initCap {
		buf = make([]byte, 0, initCap)
	} else {
		buf = buf[:0]
	}
	for {
		if len(buf) == cap(buf) {
			nextCap := cap(buf) * 2
			if nextCap < initCap {
				nextCap = initCap
			}
			nb := make([]byte, len(buf), nextCap)
			copy(nb, buf)
			buf = nb
		}
		n, rerr := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return typ, buf, nil
			}
			return 0, buf, rerr
		}
	}
}

// Transport is a frame-oriented WebSocket connection (either raw WS or Noise NK E2EE over WS).
type Transport interface {
	Read(ctx context.Context) (websocket.MessageType, []byte, error)
	Write(ctx context.Context, typ websocket.MessageType, data []byte) error
	Close(code websocket.StatusCode, reason string) error
}

type readProgressKey struct{}

// WithReadProgress returns a context under which a Transport's Read calls arrived for every piece of a frame that comes in. A large frame on a slow link takes long to arrive whole, and until then nothing else tells it from a connection that is gone.
func WithReadProgress(ctx context.Context, arrived func()) context.Context {
	return context.WithValue(ctx, readProgressKey{}, arrived)
}

// progressReader calls arrived after every read, and keeps the reads small because the WebSocket library fills the whole buffer first.
type progressReader struct {
	io.Reader
	arrived func()
}

func (r progressReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p[:min(len(p), 16*1024)])
	r.arrived()
	return n, err
}

// RawTransport adapts a plain *websocket.Conn to Transport.
type RawTransport struct {
	Conn *websocket.Conn
}

func (r RawTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	bp := rawReadBufPool.Get().(*[]byte)
	typ, raw, err := readWSMessageTo(ctx, r.Conn, *bp, rawReadPoolInitCap)
	if err != nil {
		if cap(raw) <= rawReadPoolMaxCap {
			*bp = raw[:0]
			rawReadBufPool.Put(bp)
		}
		return 0, nil, err
	}
	if cap(raw) > rawReadPoolMaxCap {
		return typ, raw, nil
	}
	out := make([]byte, len(raw))
	copy(out, raw)
	*bp = raw[:0]
	rawReadBufPool.Put(bp)
	return typ, out, nil
}

func (r RawTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	return r.Conn.Write(ctx, typ, data)
}

func (r RawTransport) Close(code websocket.StatusCode, reason string) error {
	return r.Conn.Close(code, reason)
}

// SecureTransport tunnels WebSocket text/binary frames over Noise_NK_25519_ChaChaPoly_SHA256
// with chunked authenticated records so payloads larger than 64 KiB work seamlessly.
type SecureTransport struct {
	conn     *websocket.Conn
	ch       *SecureChannel
	writeMu  sync.Mutex
	writeBuf []byte
	readMu   sync.Mutex
	readRaw  []byte
}

// HandshakeClient upgrades an existing WebSocket connection into an E2EE Noise NK SecureTransport
// using the remote daemon's X25519 static public key.
func HandshakeClient(ctx context.Context, conn *websocket.Conn, daemonStaticPub [KeyLength]byte) (*SecureTransport, error) {
	hs := NewNoiseNKInitiator(daemonStaticPub, nil)
	msg1, err := hs.WriteMessage(nil)
	if err != nil {
		return nil, err
	}
	if err := conn.Write(ctx, websocket.MessageBinary, msg1); err != nil {
		return nil, fmt.Errorf("relay write handshake msg1: %w", err)
	}
	msgType, msg2, err := conn.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("relay read handshake msg2: %w", err)
	}
	if msgType != websocket.MessageBinary {
		return nil, errors.New("relay expected binary handshake response")
	}
	if _, err := hs.ReadMessage(msg2); err != nil {
		return nil, fmt.Errorf("relay verify handshake msg2: %w", err)
	}
	sendC, recvC, err := hs.Split()
	if err != nil {
		return nil, err
	}
	return &SecureTransport{
		conn: conn,
		ch:   NewNoiseSecureChannel(sendC, recvC),
	}, nil
}

// HandshakeServer completes the server side of a Noise NK handshake over an accepted WebSocket.
func HandshakeServer(ctx context.Context, conn *websocket.Conn, staticKey KeyPair) (*SecureTransport, error) {
	msgType, msg1, err := conn.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("relay read handshake msg1: %w", err)
	}
	if msgType != websocket.MessageBinary {
		return nil, errors.New("relay expected binary handshake init")
	}
	hs := NewNoiseNKResponder(staticKey, nil)
	if _, err := hs.ReadMessage(msg1); err != nil {
		return nil, fmt.Errorf("relay verify handshake msg1: %w", err)
	}
	msg2, err := hs.WriteMessage(nil)
	if err != nil {
		return nil, err
	}
	if err := conn.Write(ctx, websocket.MessageBinary, msg2); err != nil {
		return nil, fmt.Errorf("relay write handshake msg2: %w", err)
	}
	sendC, recvC, err := hs.Split()
	if err != nil {
		return nil, err
	}
	return &SecureTransport{
		conn: conn,
		ch:   NewNoiseSecureChannel(sendC, recvC),
	}, nil
}

func (s *SecureTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	kind := FrameText
	if typ == websocket.MessageBinary {
		kind = FrameBinary
	}
	total := len(data)
	if total == 0 {
		sealed, nextBuf, err := s.ch.sealRecordInPlace(s.writeBuf, kind, recordFlagFirst|recordFlagFinal, 0, nil)
		if cap(nextBuf) <= maxRetainedTransportBuf {
			s.writeBuf = nextBuf[:0]
		} else {
			s.writeBuf = nil
		}
		if err != nil {
			return err
		}
		return s.conn.Write(ctx, websocket.MessageBinary, sealed)
	}
	for off := 0; off < total; off += MaxRecordChunkSize {
		end := min(off+MaxRecordChunkSize, total)
		var flags byte
		if off == 0 {
			flags |= recordFlagFirst
		}
		if end == total {
			flags |= recordFlagFinal
		}
		sealed, nextBuf, err := s.ch.sealRecordInPlace(s.writeBuf, kind, flags, uint32(total), data[off:end])
		if cap(nextBuf) <= maxRetainedTransportBuf {
			s.writeBuf = nextBuf[:0]
		} else {
			s.writeBuf = nil
		}
		if err != nil {
			return err
		}
		if err := s.conn.Write(ctx, websocket.MessageBinary, sealed); err != nil {
			return err
		}
	}
	return nil
}

func (s *SecureTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()

	var (
		assembled []byte
		expected  uint32
		kind      FrameKind
		started   bool
	)
	for {
		msgType, raw, err := readWSMessageTo(ctx, s.conn, s.readRaw, secureReadRawInitCap)
		if cap(raw) <= maxRetainedTransportBuf {
			s.readRaw = raw[:0]
		} else {
			s.readRaw = nil
		}
		if err != nil {
			return 0, nil, err
		}
		if msgType != websocket.MessageBinary {
			continue
		}
		k, rec, err := s.ch.openInPlace(raw)
		if err != nil {
			return 0, nil, fmt.Errorf("relay decrypt: %w", err)
		}
		if len(rec) < 5 {
			return 0, nil, errors.New("relay record too short")
		}
		flags := rec[0]
		total := binary.BigEndian.Uint32(rec[1:5])
		chunk := rec[5:]
		if flags&recordFlagFirst != 0 {
			if total > 32*1024*1024 {
				return 0, nil, errors.New("relay record exceeds maximum size")
			}
			kind = k
			expected = total
			if flags&recordFlagFinal != 0 {
				if uint32(len(chunk)) != expected {
					return 0, nil, fmt.Errorf("relay length mismatch: got %d want %d", len(chunk), expected)
				}
				out := make([]byte, len(chunk))
				copy(out, chunk)
				wsType := websocket.MessageText
				if kind == FrameBinary {
					wsType = websocket.MessageBinary
				}
				return wsType, out, nil
			}
			assembled = make([]byte, 0, total)
			started = true
		}
		if !started {
			return 0, nil, errors.New("relay continuation chunk without first chunk")
		}
		assembled = append(assembled, chunk...)
		if flags&recordFlagFinal != 0 {
			if uint32(len(assembled)) != expected {
				return 0, nil, fmt.Errorf("relay length mismatch: got %d want %d", len(assembled), expected)
			}
			wsType := websocket.MessageText
			if kind == FrameBinary {
				wsType = websocket.MessageBinary
			}
			return wsType, assembled, nil
		}
	}
}

func (s *SecureTransport) Close(code websocket.StatusCode, reason string) error {
	return s.conn.Close(code, reason)
}
