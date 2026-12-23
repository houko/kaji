package protocol

import "fmt"

const (
	// ProtocolVersion is the newest WebSocket wire protocol version this build speaks.
	ProtocolVersion = 1
	// MinProtocolVersion is the oldest one it still speaks. Raise it only together with dropping the code for the versions below.
	MinProtocolVersion = 1
)

// ProtocolRange is the span of wire protocol versions one side of a connection speaks.
type ProtocolRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// SupportedProtocols is the range of this build.
func SupportedProtocols() ProtocolRange {
	return ProtocolRange{Min: MinProtocolVersion, Max: ProtocolVersion}
}

// AnnouncedProtocols reads the range a peer or a release announces. Builds that predate the range name only their newest version, and the oldest ones name none and speak version 1.
func AnnouncedProtocols(oldest, newest int) ProtocolRange {
	if newest <= 0 {
		newest = 1
	}
	if oldest <= 0 || oldest > newest {
		oldest = newest
	}
	return ProtocolRange{Min: oldest, Max: newest}
}

// Common returns the newest version both ranges hold.
func (r ProtocolRange) Common(other ProtocolRange) (int, bool) {
	v := min(r.Max, other.Max)
	return v, v >= max(r.Min, other.Min)
}

func (r ProtocolRange) String() string {
	if r.Min == r.Max {
		return fmt.Sprint(r.Max)
	}
	return fmt.Sprintf("%d-%d", r.Min, r.Max)
}

// HelloProtocolMismatch is the code of a hello rejected because the two sides share no protocol version.
const HelloProtocolMismatch = "protocol_mismatch"

// HelloRejectedPayload is the status frame a daemon sends before it closes the socket of a hello it does not accept.
type HelloRejectedPayload struct {
	Status string `json:"status"` // "hello.rejected"
	Error  string `json:"error"`
	Code   string `json:"code,omitempty"`
	// Protocols is the daemon's range, set with HelloProtocolMismatch.
	Protocols *ProtocolRange `json:"protocols,omitempty"`
	// Version is the daemon's release version, set with HelloProtocolMismatch.
	Version string `json:"version,omitempty"`
}

// ProtocolMismatchError reports a client and a daemon that share no protocol version.
type ProtocolMismatchError struct {
	Client, Daemon ProtocolRange
	// DaemonVersion is the daemon's release version, "" when unknown.
	DaemonVersion string
}

// DaemonOutdated reports whether the daemon is the side to upgrade; otherwise it is the client.
func (e *ProtocolMismatchError) DaemonOutdated() bool { return e.Daemon.Max < e.Client.Min }

func (e *ProtocolMismatchError) Error() string {
	side := "the app or CLI that connects"
	if e.DaemonOutdated() {
		side = "the daemon"
	}
	return fmt.Sprintf("the daemon speaks protocol version %s and the client %s: upgrade %s", e.Daemon, e.Client, side)
}

// NegotiateProtocol picks the version of a connection, or fails with a ProtocolMismatchError.
func NegotiateProtocol(client, daemon ProtocolRange) (int, error) {
	v, ok := client.Common(daemon)
	if !ok {
		return 0, &ProtocolMismatchError{Client: client, Daemon: daemon}
	}
	return v, nil
}
