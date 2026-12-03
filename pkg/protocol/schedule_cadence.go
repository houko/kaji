package protocol

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Script health states reported in ScriptStatus.Health.
const (
	ScriptHealthPending   = "pending"
	ScriptHealthHealthy   = "healthy"
	ScriptHealthUnhealthy = "unhealthy"
)

// Schedule isolation modes for new-agent runs.
const (
	ScheduleIsolationNone     = ""
	ScheduleIsolationLocal    = "local"
	ScheduleIsolationWorktree = "worktree"
)

// Schedule run statuses.
const (
	ScheduleRunRunning   = "running"
	ScheduleRunCompleted = "completed"
	ScheduleRunFailed    = "failed"
	// ScheduleRunSkipped is a run whose pre-run gate exited 2: no agent started and nothing notifies.
	ScheduleRunSkipped = "skipped"
)

// TargetsAgent reports whether each run prompts an existing agent (heartbeat) instead of creating one.
func (s Schedule) TargetsAgent() bool { return strings.TrimSpace(s.TargetAgentID) != "" }

// Every returns the interval cadence, or 0 for cron schedules.
func (s Schedule) Every() time.Duration { return time.Duration(s.EveryMs) * time.Millisecond }

// CadenceLabel renders the cadence compactly, e.g. "every 30m" or "0 9 * * 1-5 (Asia/Tokyo)".
func (s Schedule) CadenceLabel() string {
	if s.EveryMs > 0 {
		return "every " + FormatEveryDuration(s.Every())
	}
	if s.Timezone != "" {
		return s.Cron + " (" + s.Timezone + ")"
	}
	return s.Cron
}

// ParseEveryDuration parses an interval such as "90s", "30m", "1h30m" or "2d" (days are 24h).
func ParseEveryDuration(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return 0, fmt.Errorf("duration is empty")
	}
	var d time.Duration
	if strings.HasSuffix(raw, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(raw, "d"))
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		d = parsed
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", raw)
	}
	return d, nil
}

// FormatEveryDuration renders a duration as compact h/m/s parts, e.g. "1h30m" or "45s".
func FormatEveryDuration(d time.Duration) string {
	var b strings.Builder
	if h := int64(d / time.Hour); h > 0 {
		fmt.Fprintf(&b, "%dh", h)
		d -= time.Duration(h) * time.Hour
	}
	if m := int64(d / time.Minute); m > 0 {
		fmt.Fprintf(&b, "%dm", m)
		d -= time.Duration(m) * time.Minute
	}
	if s := int64(d / time.Second); s > 0 || b.Len() == 0 {
		fmt.Fprintf(&b, "%ds", s)
	}
	return b.String()
}
