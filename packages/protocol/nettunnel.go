package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Network tunnel wire format, matching Paseo packages/protocol/src/network-tunnel/internal/codec.ts: a 16-byte big-endian header (version u8, type u8, flags u16, streamId u32, payloadLength u32, reserved u32) followed by the payload.
const (
	NetTunnelVersion              = 1
	NetTunnelHeaderBytes          = 16
	NetTunnelMaxDataPayload       = 64 * 1024
	NetTunnelInitialStreamWindow  = 512 * 1024
	NetTunnelInitialConnWindow    = 4 * 1024 * 1024
	NetTunnelMaxConcurrentStreams = 256
	netTunnelMaxHostBytes         = 1024
	netTunnelMaxCloseMessage      = 1024
	netTunnelMaxPingPayload       = 64
)

// NetTunnelFrameType identifies a network tunnel frame.
type NetTunnelFrameType uint8

const (
	NetTunnelOpen         NetTunnelFrameType = 1
	NetTunnelOpened       NetTunnelFrameType = 2
	NetTunnelData         NetTunnelFrameType = 3
	NetTunnelWindowUpdate NetTunnelFrameType = 4
	NetTunnelHalfClose    NetTunnelFrameType = 5
	NetTunnelClose        NetTunnelFrameType = 6
	NetTunnelPing         NetTunnelFrameType = 7
	NetTunnelPong         NetTunnelFrameType = 8
)

// NetTunnelCloseReason explains why a stream closed.
type NetTunnelCloseReason uint16

const (
	NetTunnelCloseNormal NetTunnelCloseReason = iota
	NetTunnelCloseRemoteClosed
	NetTunnelCloseConnectRefused
	NetTunnelCloseHostUnreachable
	NetTunnelCloseDNSFailed
	NetTunnelClosePolicyDenied
	NetTunnelCloseTimeout
	NetTunnelCloseStreamLimitExceeded
	NetTunnelCloseFlowControlError
	NetTunnelCloseProtocolError
	NetTunnelCloseInternalError
	NetTunnelCloseReset
)

// NetTunnelFrame is one decoded frame. Host/Port are set for Open, Window for Opened and WindowUpdate, Data for Data/Ping/Pong, Reason/Message for Close.
type NetTunnelFrame struct {
	Type     NetTunnelFrameType
	Flags    uint16
	StreamID uint32
	Host     string
	Port     uint16
	Window   uint32
	Data     []byte
	Reason   NetTunnelCloseReason
	Message  string
}

var errNetTunnelStreamID = errors.New("network tunnel: stream frame requires streamId >= 1")

// EncodeNetTunnelFrame serializes a frame.
func EncodeNetTunnelFrame(f NetTunnelFrame) ([]byte, error) {
	var payload []byte
	switch f.Type {
	case NetTunnelOpen:
		if f.StreamID == 0 {
			return nil, errNetTunnelStreamID
		}
		if f.Port == 0 {
			return nil, fmt.Errorf("network tunnel: invalid port %d", f.Port)
		}
		if len(f.Host) == 0 || len(f.Host) > netTunnelMaxHostBytes {
			return nil, fmt.Errorf("network tunnel: invalid host length %d", len(f.Host))
		}
		payload = make([]byte, 4+len(f.Host))
		binary.BigEndian.PutUint16(payload[0:2], f.Port)
		binary.BigEndian.PutUint16(payload[2:4], uint16(len(f.Host)))
		copy(payload[4:], f.Host)
	case NetTunnelOpened:
		if f.StreamID == 0 {
			return nil, errNetTunnelStreamID
		}
		payload = binary.BigEndian.AppendUint32(nil, f.Window)
	case NetTunnelData:
		if f.StreamID == 0 {
			return nil, errNetTunnelStreamID
		}
		if len(f.Data) > NetTunnelMaxDataPayload {
			return nil, fmt.Errorf("network tunnel: data payload %d exceeds max %d", len(f.Data), NetTunnelMaxDataPayload)
		}
		payload = f.Data
	case NetTunnelWindowUpdate:
		if f.Window == 0 {
			return nil, errors.New("network tunnel: window update credit must be > 0")
		}
		payload = binary.BigEndian.AppendUint32(nil, f.Window)
	case NetTunnelHalfClose:
		if f.StreamID == 0 {
			return nil, errNetTunnelStreamID
		}
	case NetTunnelClose:
		if f.StreamID == 0 {
			return nil, errNetTunnelStreamID
		}
		if f.Reason > NetTunnelCloseReset {
			return nil, fmt.Errorf("network tunnel: invalid close reason %d", f.Reason)
		}
		if len(f.Message) > netTunnelMaxCloseMessage {
			return nil, errors.New("network tunnel: close message too long")
		}
		payload = make([]byte, 2+len(f.Message))
		binary.BigEndian.PutUint16(payload[0:2], uint16(f.Reason))
		copy(payload[2:], f.Message)
	case NetTunnelPing, NetTunnelPong:
		if len(f.Data) > netTunnelMaxPingPayload {
			return nil, errors.New("network tunnel: ping payload too long")
		}
		f.StreamID = 0
		payload = f.Data
	default:
		return nil, fmt.Errorf("network tunnel: unknown frame type %d", f.Type)
	}
	out := make([]byte, NetTunnelHeaderBytes+len(payload))
	out[0] = NetTunnelVersion
	out[1] = byte(f.Type)
	binary.BigEndian.PutUint16(out[2:4], f.Flags)
	binary.BigEndian.PutUint32(out[4:8], f.StreamID)
	binary.BigEndian.PutUint32(out[8:12], uint32(len(payload)))
	copy(out[NetTunnelHeaderBytes:], payload)
	return out, nil
}

// DecodeNetTunnelFrame parses a frame and validates its header and payload.
func DecodeNetTunnelFrame(b []byte) (NetTunnelFrame, error) {
	var f NetTunnelFrame
	if len(b) < NetTunnelHeaderBytes {
		return f, errors.New("network tunnel: truncated header")
	}
	if b[0] != NetTunnelVersion {
		return f, fmt.Errorf("network tunnel: unsupported version %d", b[0])
	}
	f.Type = NetTunnelFrameType(b[1])
	f.Flags = binary.BigEndian.Uint16(b[2:4])
	f.StreamID = binary.BigEndian.Uint32(b[4:8])
	n := binary.BigEndian.Uint32(b[8:12])
	if binary.BigEndian.Uint32(b[12:16]) != 0 {
		return f, errors.New("network tunnel: reserved header bits set")
	}
	if int(n) != len(b)-NetTunnelHeaderBytes {
		return f, errors.New("network tunnel: length mismatch")
	}
	p := b[NetTunnelHeaderBytes:]
	needStream := func() error {
		if f.StreamID == 0 {
			return errNetTunnelStreamID
		}
		return nil
	}
	switch f.Type {
	case NetTunnelOpen:
		if err := needStream(); err != nil {
			return f, err
		}
		if len(p) < 4 {
			return f, errors.New("network tunnel: invalid open payload")
		}
		f.Port = binary.BigEndian.Uint16(p[0:2])
		hl := int(binary.BigEndian.Uint16(p[2:4]))
		if f.Port == 0 || hl == 0 || hl > netTunnelMaxHostBytes || len(p) != 4+hl {
			return f, errors.New("network tunnel: invalid open payload")
		}
		if !utf8.Valid(p[4:]) {
			return f, errors.New("network tunnel: invalid UTF-8 in host")
		}
		f.Host = string(p[4:])
	case NetTunnelOpened, NetTunnelWindowUpdate:
		if f.Type == NetTunnelOpened {
			if err := needStream(); err != nil {
				return f, err
			}
		}
		if len(p) != 4 {
			return f, errors.New("network tunnel: invalid window payload")
		}
		f.Window = binary.BigEndian.Uint32(p)
		if f.Type == NetTunnelWindowUpdate && f.Window == 0 {
			return f, errors.New("network tunnel: window update credit must be > 0")
		}
	case NetTunnelData:
		if err := needStream(); err != nil {
			return f, err
		}
		if len(p) > NetTunnelMaxDataPayload {
			return f, errors.New("network tunnel: data payload too large")
		}
		f.Data = p
	case NetTunnelHalfClose:
		if err := needStream(); err != nil {
			return f, err
		}
		if len(p) != 0 {
			return f, errors.New("network tunnel: half close carries no payload")
		}
	case NetTunnelClose:
		if err := needStream(); err != nil {
			return f, err
		}
		if len(p) < 2 || len(p) > 2+netTunnelMaxCloseMessage {
			return f, errors.New("network tunnel: invalid close payload")
		}
		f.Reason = NetTunnelCloseReason(binary.BigEndian.Uint16(p[0:2]))
		if f.Reason > NetTunnelCloseReset {
			return f, errors.New("network tunnel: invalid close reason")
		}
		if !utf8.Valid(p[2:]) {
			return f, errors.New("network tunnel: invalid UTF-8 in close message")
		}
		f.Message = string(p[2:])
	case NetTunnelPing, NetTunnelPong:
		if f.StreamID != 0 {
			return f, errors.New("network tunnel: ping/pong must use streamId 0")
		}
		if len(p) > netTunnelMaxPingPayload {
			return f, errors.New("network tunnel: ping payload too long")
		}
		f.Data = p
	default:
		return f, fmt.Errorf("network tunnel: unknown frame type %d", f.Type)
	}
	return f, nil
}
