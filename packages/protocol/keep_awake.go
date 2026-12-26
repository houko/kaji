package protocol

// Keep-awake RPCs and event (Orca's computer-awake mode): the daemon holds an OS sleep assertion always, never, or while sessions, schedule runs and workflow runs are working.
const (
	MsgKeepAwakeGetReq  = "daemon.keep_awake.get.request"
	MsgKeepAwakeGetResp = "daemon.keep_awake.get.response"
	MsgKeepAwakeSetReq  = "daemon.keep_awake.set.request"
	MsgKeepAwakeSetResp = "daemon.keep_awake.set.response"
	// MsgKeepAwakeChanged pushes a KeepAwakeStatus whenever the mode, the hold or its error changes.
	MsgKeepAwakeChanged = "daemon.keep_awake.changed"
)

// KeepAwakeMode is DaemonConfig.KeepAwake: whether the daemon keeps its host from idle-sleeping.
type KeepAwakeMode string

const (
	KeepAwakeOff KeepAwakeMode = "off"
	KeepAwakeOn  KeepAwakeMode = "on"
	// KeepAwakeSession holds the assertion only while a session, schedule run or workflow run is working; it is the default.
	KeepAwakeSession KeepAwakeMode = "session"
)

// KeepAwakeModes lists the modes in the order clients offer them.
var KeepAwakeModes = []KeepAwakeMode{KeepAwakeOff, KeepAwakeOn, KeepAwakeSession}

// ParseKeepAwakeMode accepts off, on and session, plus Orca's "auto" spelling of session.
func ParseKeepAwakeMode(s string) (KeepAwakeMode, bool) {
	switch KeepAwakeMode(s) {
	case KeepAwakeOff, KeepAwakeOn, KeepAwakeSession:
		return KeepAwakeMode(s), true
	case "auto":
		return KeepAwakeSession, true
	}
	return "", false
}

// KeepAwakeMode returns the configured mode, falling back to KeepAwakeSession when the key is unset or unrecognized.
func (c DaemonConfig) KeepAwakeMode() KeepAwakeMode {
	if m, ok := ParseKeepAwakeMode(string(c.KeepAwake)); ok {
		return m
	}
	return KeepAwakeSession
}

// KeepAwakeStatus is the daemon's keep-awake mode and whether it holds the sleep assertion right now.
type KeepAwakeStatus struct {
	Mode   KeepAwakeMode `json:"mode"`
	Active bool          `json:"active"`
	// Partial is true while Active holds back only what suspends the computer without a desktop: one that runs on it can still put it to sleep.
	Partial bool `json:"partial,omitempty"`
	// Supported is false on platforms without a sleep assertion.
	Supported bool `json:"supported"`
	// Error is why the last attempt to hold the assertion failed, empty while it holds or is not wanted.
	Error string `json:"error,omitempty"`
}

// KeepAwakeSetRequest changes DaemonConfig.KeepAwake and applies it at once.
type KeepAwakeSetRequest struct {
	Mode KeepAwakeMode `json:"mode"`
}
