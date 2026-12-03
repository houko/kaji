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
	// ScheduleRunInterrupted is a run the daemon was still working on when it stopped or crashed; unlike a failure, nothing in the run itself went wrong.
	ScheduleRunInterrupted = "interrupted"
)

// Reasons a due run of a heartbeat schedule was deferred instead of prompting its target agent (ScheduleDeferral.LastReason).
const (
	// ScheduleDeferAgentRunning: the target agent was working on a turn.
	ScheduleDeferAgentRunning = "agent-running"
	// ScheduleDeferUserActive: someone sent the target agent a message within the last minute.
	ScheduleDeferUserActive = "user-active"
	// ScheduleDeferUsageLimit: the target agent waits for its account usage limit to reset.
	ScheduleDeferUsageLimit = "usage-limit"
	// ScheduleDeferDaemonRestart: the daemon was settling for an update restart.
	ScheduleDeferDaemonRestart = "daemon-restart"
)

// ScheduleDeferral tracks consecutive deferred runs of a schedule (Cindy's consecutiveDeferrals), so a schedule that keeps finding its agent busy is visible. It is cleared when a run reaches its agent.
type ScheduleDeferral struct {
	Count      int       `json:"count"`
	Since      time.Time `json:"since"`
	LastReason string    `json:"lastReason"`
	// RetryAt is when the deferred run is tried again; the delay doubles with each deferral up to ScheduleDeferMaxDelay.
	RetryAt time.Time `json:"retryAt"`
}

// Deferral backoff: the first retry waits ScheduleDeferBaseDelay and each further deferral doubles it, up to ScheduleDeferMaxDelay.
const (
	ScheduleDeferBaseDelay = time.Minute
	ScheduleDeferMaxDelay  = 15 * time.Minute
)

// ScheduleDeferDelay is the wait before retrying the count-th consecutive deferral.
func ScheduleDeferDelay(count int) time.Duration {
	d := ScheduleDeferBaseDelay
	for i := 1; i < count && d < ScheduleDeferMaxDelay; i++ {
		d *= 2
	}
	return min(d, ScheduleDeferMaxDelay)
}

// Schedule runtime RPC and push (Cindy's SchedulerRuntimeSnapshot): which runs hold a slot, which due runs wait for one and which schedules are deferred.
const (
	MsgScheduleRuntimeReq  = "schedule.runtime.request"
	MsgScheduleRuntimeResp = "schedule.runtime.response"
	// MsgScheduleRuntimeSnapshot pushes a ScheduleRuntimeSnapshot whenever a run takes or releases a slot, starts waiting, or a schedule is deferred or caught up.
	MsgScheduleRuntimeSnapshot = "schedule.runtime_snapshot"
)

// Phases of an in-flight schedule run.
const (
	// ScheduleRunPhaseGating: the run's pre-run check is deciding whether it runs.
	ScheduleRunPhaseGating = "gating"
	// ScheduleRunPhaseRunning: the run's agent is working.
	ScheduleRunPhaseRunning = "running"
)

// ScheduleRuntimeSnapshot is the daemon's live schedule run state; it is not persisted.
type ScheduleRuntimeSnapshot struct {
	// SlotsInUse counts the runs holding one of MaxConcurrentRuns slots.
	SlotsInUse        int                   `json:"slotsInUse"`
	MaxConcurrentRuns int                   `json:"maxConcurrentRuns"`
	InFlight          []ScheduleInFlightRun `json:"inFlight,omitempty"`
	// Waiting lists the schedules whose due run waits for a free slot, in the order they get one.
	Waiting []string `json:"waiting,omitempty"`
	// Deferred lists the schedules whose run is deferred (see Schedule.Deferred).
	Deferred []string `json:"deferred,omitempty"`
}

// ScheduleInFlightRun is one run holding a slot.
type ScheduleInFlightRun struct {
	ScheduleID string    `json:"scheduleId"`
	RunID      string    `json:"runId"`
	Phase      string    `json:"phase"`
	StartedAt  time.Time `json:"startedAt"`
}

// SchedulesConfig is DaemonConfig.Schedules: how many schedule runs work at once and how long their turns may go without progress.
type SchedulesConfig struct {
	// MaxConcurrentRuns caps the schedule runs working at once; due runs past the cap wait for a slot in the order they came due. Only schedule runs take slots: agents started by people, by other agents or by workflows do not count. 0 uses DefaultScheduleMaxConcurrentRuns.
	MaxConcurrentRuns int `json:"maxConcurrentRuns" yaml:"max_concurrent_runs"`
	// StallMinutes is the turn stall limit of schedule runs, overriding turn_stall_minutes for their turns; 0 follows turn_stall_minutes.
	StallMinutes int `json:"stallMinutes" yaml:"stall_minutes"`
}

// Schedule run limits.
const (
	DefaultScheduleMaxConcurrentRuns = 4
	MaxScheduleConcurrentRuns        = 64
	DefaultScheduleStallMinutes      = 30
)

// EffectiveMaxConcurrentRuns is the slot count the runner uses.
func (c SchedulesConfig) EffectiveMaxConcurrentRuns() int {
	if c.MaxConcurrentRuns <= 0 {
		return DefaultScheduleMaxConcurrentRuns
	}
	return min(c.MaxConcurrentRuns, MaxScheduleConcurrentRuns)
}

// Validate rejects limits the runner cannot use.
func (c SchedulesConfig) Validate() error {
	if c.MaxConcurrentRuns < 0 || c.MaxConcurrentRuns > MaxScheduleConcurrentRuns {
		return fmt.Errorf("schedules.max_concurrent_runs must be between 0 and %d, got %d", MaxScheduleConcurrentRuns, c.MaxConcurrentRuns)
	}
	if err := ValidateTurnStallMinutes(c.StallMinutes); err != nil {
		return fmt.Errorf("schedules.stall_minutes: %w", err)
	}
	return nil
}

// TargetsAgent reports whether each run prompts an existing agent (heartbeat) instead of creating one.
func (s Schedule) TargetsAgent() bool { return strings.TrimSpace(s.TargetAgentID) != "" }

// Every returns the interval cadence, or 0 for cron schedules.
func (s Schedule) Every() time.Duration { return time.Duration(s.EveryMs) * time.Millisecond }

// CadenceLabel renders the cadence compactly, e.g. "every 30m", "0 9 * * 1-5 (Asia/Tokyo)" or "on events" for a schedule only its triggers start.
func (s Schedule) CadenceLabel() string {
	if s.EventOnly() {
		return "on events"
	}
	if s.EveryMs > 0 {
		return "every " + FormatEveryDuration(s.Every())
	}
	if s.Timezone != "" {
		return s.Cron + " (" + s.Timezone + ")"
	}
	return s.Cron
}

// MonthlyCron is a cron expression of the form "M H D * *": one fixed day of every month. Its Next clamps D to the month's last day, so a schedule on the 31st also runs at the end of shorter months instead of skipping them (Cindy's monthlyClamp).
type MonthlyCron struct {
	Minute, Hour, Day int
	// Location is the zone the day and time are read in; nil is UTC.
	Location *time.Location
}

// ParseMonthlyCron recognizes "M H D * *" with plain numbers; every other form (lists, ranges, steps, a month or weekday field) keeps standard cron semantics.
func ParseMonthlyCron(expr string, loc *time.Location) (MonthlyCron, bool) {
	f := strings.Fields(expr)
	if len(f) != 5 || f[3] != "*" || f[4] != "*" {
		return MonthlyCron{}, false
	}
	var n [3]int
	for i := range n {
		v, err := strconv.Atoi(f[i])
		if err != nil || strings.ContainsAny(f[i], "+-") {
			return MonthlyCron{}, false
		}
		n[i] = v
	}
	if n[0] > 59 || n[1] > 23 || n[2] < 1 || n[2] > 31 {
		return MonthlyCron{}, false
	}
	return MonthlyCron{Minute: n[0], Hour: n[1], Day: n[2], Location: loc}, true
}

// Next returns the first fire strictly after t.
func (m MonthlyCron) Next(t time.Time) time.Time {
	loc := m.Location
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	year, month := local.Year(), local.Month()
	for range 14 {
		// Day 0 of the next month is the last day of this one.
		last := time.Date(year, month+1, 0, 0, 0, 0, 0, loc).Day()
		at := time.Date(year, month, min(m.Day, last), m.Hour, m.Minute, 0, 0, loc)
		if at.After(t) {
			return at
		}
		month++
		if month > time.December {
			month, year = time.January, year+1
		}
	}
	return time.Time{}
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
