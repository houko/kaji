package relay

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	"github.com/coder/websocket"
)

const (
	// MaxRecordChunkSize keeps every Noise AEAD ciphertext well under the 65535-byte Noise limit.
	MaxRecordChunkSize = 56 * 1024
	recordFlagFirst    = 0x01
	recordFlagFinal    = 0x02
)

// Transport is a frame-oriented WebSocket connection (either raw WS or Noise NK E2EE over WS).
type Transport interface {
	Read(ctx context.Context) (websocket.MessageType, []byte, error)
	Write(ctx context.Context, typ websocket.MessageType, data []byte) error
	Close(code websocket.StatusCode, reason string) error
}

// RawTransport adapts a plain *websocket.Conn to Transport.
type RawTransport struct {
	Conn *websocket.Conn
}

func (r RawTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	return r.Conn.Read(ctx)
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
	conn    *websocket.Conn
	ch      *SecureChannel
	writeMu sync.Mutex
	readMu  sync.Mutex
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
		rec := make([]byte, 5)
		rec[0] = recordFlagFirst | recordFlagFinal
		binary.BigEndian.PutUint32(rec[1:5], 0)
		sealed, err := s.ch.Seal(kind, rec)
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
		chunk := data[off:end]
		rec := make([]byte, 5+len(chunk))
		rec[0] = flags
		binary.BigEndian.PutUint32(rec[1:5], uint32(total))
		copy(rec[5:], chunk)
		sealed, err := s.ch.Seal(kind, rec)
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
		msgType, raw, err := s.conn.Read(ctx)
		if err != nil {
			return 0, nil, err
		}
		if msgType != websocket.MessageBinary {
			continue
		}
		k, rec, err := s.ch.Open(raw)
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
