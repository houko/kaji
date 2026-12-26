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

// Schedule isolation modes for new-session runs.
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
	// ScheduleRunSkipped is a run whose pre-run gate exited 2: no session started and nothing notifies.
	ScheduleRunSkipped = "skipped"
	// ScheduleRunInterrupted is a run the daemon was still working on when it stopped or crashed; unlike a failure, nothing in the run itself went wrong.
	ScheduleRunInterrupted = "interrupted"
)

// Reasons a due run of a heartbeat schedule was deferred instead of prompting its target session (ScheduleDeferral.LastReason).
const (
	// ScheduleDeferSessionRunning: the target session was working on a turn.
	ScheduleDeferSessionRunning = "session-running"
	// ScheduleDeferUserActive: someone sent the target session a message within the last minute.
	ScheduleDeferUserActive = "user-active"
	// ScheduleDeferUsageLimit: the target session waits for its account usage limit to reset.
	ScheduleDeferUsageLimit = "usage-limit"
	// ScheduleDeferDaemonRestart: the daemon was settling for an update restart.
	ScheduleDeferDaemonRestart = "daemon-restart"
)

// ScheduleDeferral tracks consecutive deferred runs of a schedule (Cindy's consecutiveDeferrals), so a schedule that keeps finding its session busy is visible. It is cleared when a run reaches its session.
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
	// ScheduleRunPhaseRunning: the run's session is working.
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
	SessionID  string    `json:"sessionId,omitempty"`
	Phase      string    `json:"phase"`
	StartedAt  time.Time `json:"startedAt"`
}

// SchedulesConfig is DaemonConfig.Schedules: how many schedule runs work at once and how long their turns may go without progress.
type SchedulesConfig struct {
	// MaxConcurrentRuns caps the schedule runs working at once; due runs past the cap wait for a slot in the order they came due. Only schedule runs take slots: sessions started by people, by other sessions or by workflows do not count. 0 uses DefaultScheduleMaxConcurrentRuns.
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

// TargetsSession reports whether each run prompts an existing session (heartbeat) instead of creating one.
func (s Schedule) TargetsSession() bool { return strings.TrimSpace(s.TargetSessionID) != "" }

// Every returns the interval cadence, or 0 for cron schedules.
func (s Schedule) Every() time.Duration { return time.Duration(s.EveryMs) * time.Millisecond }

// MaxScheduleTimeLimitMinutes caps the time limit of a run at a week.
const MaxScheduleTimeLimitMinutes = 7 * 24 * 60

// TimeLimit is how long a run may take, 0 for no limit.
func (s Schedule) TimeLimit() time.Duration { return time.Duration(s.TimeLimitMinutes) * time.Minute }

// ParseTimeLimit parses the time limit of a run, such as "45m" or "2h", into minutes. A number alone is minutes.
func ParseTimeLimit(raw string) (int, error) {
	if _, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
		raw = strings.TrimSpace(raw) + "m"
	}
	d, err := ParseEveryDuration(raw)
	if err != nil {
		return 0, err
	}
	if d%time.Minute != 0 || d > MaxScheduleTimeLimitMinutes*time.Minute {
		return 0, fmt.Errorf("a time limit is in whole minutes, at most %s, got %q", FormatEveryDuration(MaxScheduleTimeLimitMinutes*time.Minute), strings.TrimSpace(raw))
	}
	return int(d / time.Minute), nil
}

// ParseRunTime parses the time of a one-time schedule after now: a duration from now such as "2h" or "in 1d", a time of day such as "09:00", which is the next one, a date and time such as "2026-12-27 09:00", or RFC 3339. Without an offset it is read in loc.
func ParseRunTime(raw string, now time.Time, loc *time.Location) (time.Time, error) {
	text := strings.TrimSpace(raw)
	if d, err := ParseEveryDuration(strings.TrimPrefix(text, "in ")); err == nil {
		return now.Add(d), nil
	}
	if clock, err := time.Parse("15:04", text); err == nil {
		local := now.In(loc)
		at := time.Date(local.Year(), local.Month(), local.Day(), clock.Hour(), clock.Minute(), 0, 0, loc)
		if !at.After(now) {
			at = time.Date(local.Year(), local.Month(), local.Day()+1, clock.Hour(), clock.Minute(), 0, 0, loc)
		}
		return at, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		at, err := time.ParseInLocation(layout, text, loc)
		if err != nil {
			continue
		}
		if !at.After(now) {
			return time.Time{}, fmt.Errorf("%s is in the past", at.In(loc).Format("2006-01-02 15:04"))
		}
		return at, nil
	}
	return time.Time{}, fmt.Errorf("invalid time %q (want for example 09:00, \"2026-12-27 09:00\" or 2h)", raw)
}

// CadenceLabel renders the cadence compactly, e.g. "every 30m", "0 9 * * 1-5 (Asia/Tokyo)", "once at 2026-12-27 09:00" or "on events" for a schedule only its triggers start.
func (s Schedule) CadenceLabel() string {
	if s.EventOnly() {
		return "on events"
	}
	if s.At != nil {
		return "once at " + s.At.Local().Format("2006-01-02 15:04")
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

// ParseEveryDuration parses a positive interval such as "90s", "30m", "1h30m", "2d" or "1d12h" (see ParseDuration).
func ParseEveryDuration(raw string) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, fmt.Errorf("duration is empty")
	}
	d, err := ParseDuration(raw)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", strings.TrimSpace(raw))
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
