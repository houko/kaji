package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"time"
)

// Remote desktop: a client sees the daemon machine's screen and drives its pointer and keyboard. The host turns it on (DaemonConfig.RemoteDesktop) and grants the OS permissions; frames come down as binary frames on the session's own socket, so they reach a client over the encrypted relay as everything else does.
const (
	MsgRemoteDesktopStatusReq       = "remote_desktop.status.request"
	MsgRemoteDesktopStatusResp      = "remote_desktop.status.response"
	MsgRemoteDesktopPermissionsReq  = "remote_desktop.permissions.request"
	MsgRemoteDesktopPermissionsResp = "remote_desktop.permissions.response"
	MsgRemoteDesktopStartReq        = "remote_desktop.start.request"
	MsgRemoteDesktopStartResp       = "remote_desktop.start.response"
	MsgRemoteDesktopStopReq         = "remote_desktop.stop.request"
	MsgRemoteDesktopStopResp        = "remote_desktop.stop.response"
	// MsgRemoteDesktopVideoReq asks for a ticket to open a hardware-encoded session on a socket of its own.
	MsgRemoteDesktopVideoReq  = "remote_desktop.video.request"
	MsgRemoteDesktopVideoResp = "remote_desktop.video.response"
	// MsgRemoteDesktopInput is fire-and-forget: inputs are applied in the order they arrive, and a failure comes back in the next frame's InputError.
	MsgRemoteDesktopInput = "remote_desktop.input"
	// MsgRemoteDesktopSessionsEvent tells every client who is controlling the machine now, so the host's own app can show it.
	MsgRemoteDesktopSessionsEvent = "remote_desktop.sessions"
)

// EnvelopeRemoteDesktopVideoHello is the first frame of a socket that carries an nsgo-remote session, picture, input, sound and clipboard, instead of a Kaji session; it redeems a single-use ticket. Binary messages after it are the session's bytes.
const EnvelopeRemoteDesktopVideoHello EnvelopeType = "remote_desktop_video_hello"

// RemoteDesktopViewerSilent is the reason in a RemoteDesktopOpEnd frame when the viewer took no frame for a while, as a phone in standby does. A viewer that is back can start again.
const RemoteDesktopViewerSilent = "the viewer stopped answering"

// RemoteDesktopRestarts is the reason in a RemoteDesktopOpEnd frame when the program that serves the video sessions ended without being asked to, and all of them with it. A new session starts it again.
const RemoteDesktopRestarts = "the program that shows this computer's screen ended unexpectedly"

// RemoteDesktopNoEncoder is the reason in a RemoteDesktopOpEnd frame when the computer's video encoder failed. The app goes on with single pictures; an older one shows this sentence.
const RemoteDesktopNoEncoder = "this computer cannot encode video at the moment"

// RemoteDesktopNoScreenSharing is the reason in a RemoteDesktopOpEnd frame when a locked Mac has Screen Sharing off, which its account can only be entered through. The app says it in its own words; an older one shows this sentence.
const RemoteDesktopNoScreenSharing = "the Mac is locked and has Screen Sharing off; turn it on in its System Settings, under General > Sharing, to unlock the Mac from here"

// RemoteDesktopVideoRequest asks for a video session. StreamID is picked by the client, as for RemoteDesktopStartRequest; a RemoteDesktopOpEnd frame with it says why the session ended.
type RemoteDesktopVideoRequest struct {
	StreamID uint32 `json:"streamId"`
}

// RemoteDesktopVideoTicket opens the video session's socket once.
type RemoteDesktopVideoTicket struct {
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// RemoteDesktopVideoHello is sent in the remote_desktop_video_hello envelope payload.
type RemoteDesktopVideoHello struct {
	Ticket string `json:"ticket"`
}

// Permission states of the OS grants remote desktop needs.
const (
	RemoteDesktopPermGranted = "granted"
	RemoteDesktopPermDenied  = "denied"
	// RemoteDesktopPermNotNeeded is a platform that asks for no grant, as Windows and X11.
	RemoteDesktopPermNotNeeded = "not_needed"
)

// RemoteDisplay is one of the machine's displays. Bounds are in the OS's global input coordinates (points on macOS); Scale is pixels per point.
type RemoteDisplay struct {
	ID      int     `json:"id"`
	X       int     `json:"x"`
	Y       int     `json:"y"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Scale   float64 `json:"scale"`
	Primary bool    `json:"primary,omitempty"`
	// Name is what a device is called; the machine's own displays have none.
	Name string `json:"name,omitempty"`
}

// FirstDeviceDisplayID is the least RemoteDisplay.ID of a device: a phone, tablet or emulator attached to the machine, which is shown and operated as a display of its own. X and Y are 0 and the size is in the device's pixels.
const FirstDeviceDisplayID = 1000

// IsDevice reports whether d is a device rather than one of the machine's own displays.
func (d RemoteDisplay) IsDevice() bool { return d.ID >= FirstDeviceDisplayID }

// RemoteDesktopSession is a client controlling the machine.
type RemoteDesktopSession struct {
	StreamID   uint32    `json:"streamId"`
	ClientID   string    `json:"clientId"`
	ClientName string    `json:"clientName,omitempty"`
	DisplayID  int       `json:"displayId"`
	StartedAt  time.Time `json:"startedAt"`
	// SessionID is set for a session operating the computer through the computer_* tools, which has no stream: ClientName is then the session's or its bot's name.
	SessionID string `json:"sessionId,omitempty"`
}

// RemoteDesktopStatus says whether remote desktop can run on the daemon's machine and who uses it.
type RemoteDesktopStatus struct {
	// Supported is false where the daemon cannot capture a screen: a build or platform without a backend, or a Linux host with no X11 display.
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
	// Enabled is the host's own switch, DaemonConfig.RemoteDesktop.
	Enabled bool `json:"enabled"`
	// ScreenPermission and InputPermission are the OS grants for seeing the screen and posting input (macOS Screen Recording and Accessibility).
	ScreenPermission string                 `json:"screenPermission"`
	InputPermission  string                 `json:"inputPermission"`
	Displays         []RemoteDisplay        `json:"displays,omitempty"`
	Sessions         []RemoteDesktopSession `json:"sessions,omitempty"`
}

// The OS grants a client can ask for, one at a time.
const (
	RemoteDesktopGrantScreen = "screen"
	RemoteDesktopGrantInput  = "input"
)

// RemoteDesktopPermissionsRequest asks the host's OS for a grant.
type RemoteDesktopPermissionsRequest struct {
	// Grant is RemoteDesktopGrantScreen or RemoteDesktopGrantInput; empty is every missing one.
	Grant string `json:"grant,omitempty"`
}

// RemoteDesktopStartRequest asks for a stream of displayID's screen, scaled to fit MaxWidth by MaxHeight pixels.
type RemoteDesktopStartRequest struct {
	// StreamID is picked by the client, which listens for its frames before asking.
	StreamID  uint32 `json:"streamId"`
	DisplayID int    `json:"displayId,omitempty"`
	MaxWidth  int    `json:"maxWidth"`
	MaxHeight int    `json:"maxHeight"`
	// Quality is the JPEG quality, 1 to 100; 0 is the daemon's default.
	Quality int `json:"quality,omitempty"`
	// FitWidth and FitHeight are the size of the client's screen, in its points. With both, the window in front gets that shape and the stream shows it alone, whichever window comes to the front; each gets its place back afterwards. Only with the feature RemoteDesktopFit.
	FitWidth  int `json:"fitWidth,omitempty"`
	FitHeight int `json:"fitHeight,omitempty"`
}

// RemoteDesktopStartResponse names the display the stream shows, or the part of it a fitted window covers, and the size of its frames.
type RemoteDesktopStartResponse struct {
	StreamID    uint32        `json:"streamId"`
	Display     RemoteDisplay `json:"display"`
	FrameWidth  int           `json:"frameWidth"`
	FrameHeight int           `json:"frameHeight"`
}

// RemoteDesktopStopRequest ends a stream.
type RemoteDesktopStopRequest struct {
	StreamID uint32 `json:"streamId,omitempty"`
	// All ends every client's stream, as the host does from its "being controlled" notice.
	All bool `json:"all,omitempty"`
}

// Remote desktop input kinds.
const (
	RemoteInputMove   = "move"
	RemoteInputDown   = "down"
	RemoteInputUp     = "up"
	RemoteInputClick  = "click"
	RemoteInputScroll = "scroll"
	RemoteInputKey    = "key"
	RemoteInputText   = "text"
)

// Remote desktop mouse buttons.
const (
	RemoteButtonLeft   = "left"
	RemoteButtonRight  = "right"
	RemoteButtonMiddle = "middle"
)

// Remote desktop modifiers.
const (
	RemoteModShift = "shift"
	RemoteModCtrl  = "ctrl"
	RemoteModAlt   = "alt"
	RemoteModMeta  = "cmd"
)

// RemoteDesktopInput is one pointer or keyboard event for a stream's display.
type RemoteDesktopInput struct {
	StreamID uint32 `json:"streamId"`
	Kind     string `json:"kind"`
	// X and Y place the pointer on the display, from 0 to 1 across its width and height, for move, down, up, click and scroll.
	X float64 `json:"x,omitempty"`
	Y float64 `json:"y,omitempty"`
	// Button is left, right or middle; Clicks is 2 for a double click.
	Button string `json:"button,omitempty"`
	Clicks int    `json:"clicks,omitempty"`
	// DX and DY scroll by wheel lines, positive to the right and down.
	DX int `json:"dx,omitempty"`
	DY int `json:"dy,omitempty"`
	// Key is a key name (RemoteKey*) or a single character; Down presses it and Up releases it, neither taps it.
	Key       string   `json:"key,omitempty"`
	Down      bool     `json:"down,omitempty"`
	Up        bool     `json:"up,omitempty"`
	Modifiers []string `json:"modifiers,omitempty"`
	// Text is typed as it is, for kind text.
	Text string `json:"text,omitempty"`
}

// Named keys a RemoteDesktopInput may press besides single characters.
const (
	RemoteKeyEnter     = "enter"
	RemoteKeyEscape    = "escape"
	RemoteKeyTab       = "tab"
	RemoteKeyBackspace = "backspace"
	RemoteKeyDelete    = "delete"
	RemoteKeySpace     = "space"
	RemoteKeyUp        = "up"
	RemoteKeyDown      = "down"
	RemoteKeyLeft      = "left"
	RemoteKeyRight     = "right"
	RemoteKeyHome      = "home"
	RemoteKeyEnd       = "end"
	RemoteKeyPageUp    = "pageup"
	RemoteKeyPageDown  = "pagedown"
)

// RemoteDesktopOpcode identifies binary remote desktop frames: [opcode:1][streamID:4 big-endian][payload...].
type RemoteDesktopOpcode uint8

const (
	// RemoteDesktopOpFrame carries a frame from the daemon: [header length:4][header JSON][JPEG rectangles...].
	RemoteDesktopOpFrame RemoteDesktopOpcode = 0x20
	// RemoteDesktopOpAck is the client's receipt of a frame: [seq:8], which lets the daemon send the next.
	RemoteDesktopOpAck RemoteDesktopOpcode = 0x21
	// RemoteDesktopOpEnd ends a stream from the daemon, its payload the reason.
	RemoteDesktopOpEnd RemoteDesktopOpcode = 0x22
)

// IsRemoteDesktopOpcode reports whether a binary frame's first byte is a remote desktop opcode.
func IsRemoteDesktopOpcode(b byte) bool {
	op := RemoteDesktopOpcode(b)
	return op >= RemoteDesktopOpFrame && op <= RemoteDesktopOpEnd
}

// RemoteDesktopRect is a rectangle of a frame and the length of its JPEG.
type RemoteDesktopRect struct {
	X   int `json:"x"`
	Y   int `json:"y"`
	W   int `json:"w"`
	H   int `json:"h"`
	Len int `json:"len"`
}

// RemoteDesktopFrameHeader describes a frame: the rectangles that changed since the previous one, in frame pixels. Key is set when the rectangles cover the whole frame.
type RemoteDesktopFrameHeader struct {
	Seq    uint64              `json:"seq"`
	Width  int                 `json:"width"`
	Height int                 `json:"height"`
	Key    bool                `json:"key,omitempty"`
	Rects  []RemoteDesktopRect `json:"rects"`
	// CursorX and CursorY place the pointer in the frame, -1 when it is off the display.
	CursorX int `json:"cursorX"`
	CursorY int `json:"cursorY"`
	// InputError is why the last input since the previous frame failed, as a missing Accessibility grant.
	InputError string `json:"inputError,omitempty"`
}

// RemoteDesktopFrame is a decoded frame: its header and each rectangle's JPEG.
type RemoteDesktopFrame struct {
	StreamID uint32
	Header   RemoteDesktopFrameHeader
	JPEGs    [][]byte
}

// EncodeRemoteDesktopFrame encodes a frame for streamID; jpegs follow header.Rects in order.
func EncodeRemoteDesktopFrame(streamID uint32, header RemoteDesktopFrameHeader, jpegs [][]byte) ([]byte, error) {
	if len(jpegs) != len(header.Rects) {
		return nil, errors.New("remote desktop frame: a JPEG for every rectangle")
	}
	for i := range jpegs {
		header.Rects[i].Len = len(jpegs[i])
	}
	h, err := json.Marshal(header)
	if err != nil {
		return nil, err
	}
	size := 5 + 4 + len(h)
	for _, j := range jpegs {
		size += len(j)
	}
	out := make([]byte, 0, size)
	out = append(out, byte(RemoteDesktopOpFrame))
	out = binary.BigEndian.AppendUint32(out, streamID)
	out = binary.BigEndian.AppendUint32(out, uint32(len(h)))
	out = append(out, h...)
	for _, j := range jpegs {
		out = append(out, j...)
	}
	return out, nil
}

// DecodeRemoteDesktopFrame decodes a RemoteDesktopOpFrame frame.
func DecodeRemoteDesktopFrame(raw []byte) (RemoteDesktopFrame, error) {
	if len(raw) < 9 || RemoteDesktopOpcode(raw[0]) != RemoteDesktopOpFrame {
		return RemoteDesktopFrame{}, errors.New("not a remote desktop frame")
	}
	f := RemoteDesktopFrame{StreamID: binary.BigEndian.Uint32(raw[1:5])}
	n := int(binary.BigEndian.Uint32(raw[5:9]))
	rest := raw[9:]
	if n > len(rest) {
		return f, errors.New("remote desktop frame header past its end")
	}
	if err := json.Unmarshal(rest[:n], &f.Header); err != nil {
		return f, err
	}
	rest = rest[n:]
	for _, r := range f.Header.Rects {
		if r.Len < 0 || r.Len > len(rest) || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > f.Header.Width || r.Y+r.H > f.Header.Height {
			return f, errors.New("remote desktop frame rectangle out of bounds")
		}
		f.JPEGs = append(f.JPEGs, rest[:r.Len])
		rest = rest[r.Len:]
	}
	return f, nil
}

// EncodeRemoteDesktopAck encodes the client's receipt of frame seq.
func EncodeRemoteDesktopAck(streamID uint32, seq uint64) []byte {
	out := make([]byte, 0, 13)
	out = append(out, byte(RemoteDesktopOpAck))
	out = binary.BigEndian.AppendUint32(out, streamID)
	return binary.BigEndian.AppendUint64(out, seq)
}

// EncodeRemoteDesktopEnd encodes the end of a stream with its reason.
func EncodeRemoteDesktopEnd(streamID uint32, reason string) []byte {
	out := make([]byte, 0, 5+len(reason))
	out = append(out, byte(RemoteDesktopOpEnd))
	out = binary.BigEndian.AppendUint32(out, streamID)
	return append(out, reason...)
}

// DecodeRemoteDesktopControl decodes an ack or end frame: its opcode, stream, the acked seq for an ack and the reason for an end.
func DecodeRemoteDesktopControl(raw []byte) (op RemoteDesktopOpcode, streamID uint32, seq uint64, reason string, err error) {
	if len(raw) < 5 {
		return 0, 0, 0, "", errors.New("remote desktop frame too short")
	}
	op = RemoteDesktopOpcode(raw[0])
	streamID = binary.BigEndian.Uint32(raw[1:5])
	switch op {
	case RemoteDesktopOpAck:
		if len(raw) != 13 {
			return op, streamID, 0, "", errors.New("remote desktop ack of the wrong length")
		}
		return op, streamID, binary.BigEndian.Uint64(raw[5:13]), "", nil
	case RemoteDesktopOpEnd:
		return op, streamID, 0, string(raw[5:]), nil
	}
	return op, streamID, 0, "", errors.New("not a remote desktop control frame")
}
