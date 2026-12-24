package localdaemon

import (
	"errors"
	"time"
)

// HealthTimeout bounds how long a replacement daemon has to answer /health before Replace rolls back to the previous one.
const HealthTimeout = 60 * time.Second

// PendingUpdate is an app-managed daemon of another version that Launch adopted instead of stopping.
type PendingUpdate struct {
	From string
	To   string
	// Executable is the binary the adopted daemon runs (from its PID record; empty from daemons that predate it), started again when the new version fails to come up.
	Executable string
	// TargetSHA256 is set when the pending update replaces a binary at the same marketing version whose digest changed.
	TargetSHA256 string
	// picked is set when the user chose the target build, which then replaces a newer daemon too.
	picked bool
}

// ReplaceResult reports what Replace did.
type ReplaceResult struct {
	// Version is the version of the daemon now running.
	Version string
	// RolledBack is set when the new version did not come up and the previous binary was started again.
	RolledBack bool
	// LogPath is the daemon log, which says why a new version failed.
	LogPath string
}

// ErrReplaceFailed is returned, wrapped, when the new daemon did not come up and the previous one could not be started again.
var ErrReplaceFailed = errors.New("the updated daemon did not start")

// ErrNoDaemonBinary is returned when no kaji-cli binary is available to launch the local daemon.
var ErrNoDaemonBinary = errors.New("no kaji-cli daemon binary found; install or build kaji-cli, or set KAJI_CLI_PATH")

// UpdateRestartAllowed reports whether another update restart fits maxPerDay restarts in the local calendar day of now, given the times of earlier ones; when it does not, retryAt is the start of the next day.
func UpdateRestartAllowed(history []time.Time, maxPerDay int, now time.Time) (allowed bool, retryAt time.Time) {
	y, m, d := now.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	count := 0
	for _, t := range history {
		if !t.Before(dayStart) && !t.After(now) {
			count++
		}
	}
	if count < maxPerDay {
		return true, time.Time{}
	}
	return false, dayStart.AddDate(0, 0, 1)
}

// PruneRestartHistory keeps the restart times of the local day of now, the only ones UpdateRestartAllowed counts.
func PruneRestartHistory(history []time.Time, now time.Time) []time.Time {
	y, m, d := now.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	var out []time.Time
	for _, t := range history {
		if !t.Before(dayStart) {
			out = append(out, t)
		}
	}
	return out
}
