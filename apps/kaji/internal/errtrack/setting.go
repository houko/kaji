package errtrack

import (
	"os"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// EnvVar turns the reports off for the process that has it set to off, whatever the setting says.
const EnvVar = "KAJI_CRASH_REPORTS"

// Setting is the user's choice to send reports, off until they turn it on. It keeps when they did, in Unix milliseconds, rather than a bool, as a crash from before that is not theirs to send.
type Setting struct {
	since *core.Persisted[int64]
}

// NewSetting is the setting as cx's storage keeps it.
func NewSetting(cx *core.Scope) Setting {
	return Setting{since: core.NewPersisted(cx, "kaji.crashReportsSince", int64(0), core.PersistOptions{})}
}

// On reports whether reports may be sent, subscribing the running computation.
func (s Setting) On() bool { return s.Since() != 0 }

// Since is when the user turned the reports on, 0 while none may be sent.
func (s Setting) Since() int64 {
	since := s.since.Get()
	if ForcedOff() {
		return 0
	}
	return since
}

// Set saves the choice. Turning the reports off drops those waiting at once, also when the choice cannot be saved.
func (s Setting) Set(on bool) error {
	if !on {
		stop()
		return s.since.Set(0)
	}
	return s.since.Set(time.Now().UnixMilli())
}

// ForcedOff reports whether EnvVar turns the reports off.
func ForcedOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvVar))) {
	case "off", "0", "false", "no":
		return true
	}
	return false
}
