package protocol

// Session labels that link a scheduled run to the session it dispatched.
const (
	LabelScheduleID  = "kaji.schedule-id"
	LabelScheduleRun = "kaji.schedule-run"
	// LabelScheduleSilent names the silent run a session's current turn belongs to; while it is set, a successful finish raises no attention.
	LabelScheduleSilent = "kaji.schedule-silent"
)

// Pre-run gate decisions recorded in ScheduleHookResult.Decision.
const (
	ScheduleHookRun   = "run"
	ScheduleHookSkip  = "skip"
	ScheduleHookBlock = "block"
)

// ScheduleHookOutputLimit caps the stdout and stderr tails kept with a run.
const ScheduleHookOutputLimit = 8 * 1024

// ScheduleHook is a schedule's pre-run gate: a command run with the user's login shell in the run's working directory, with the run context as JSON on stdin.
type ScheduleHook struct {
	Command string `json:"command"`
	// TimeoutMs kills the command and fails the run after this long; 0 means no timeout.
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// ScheduleHookInput is the JSON a pre-run gate reads on stdin.
type ScheduleHookInput struct {
	ScheduleID string `json:"scheduleId"`
	Name       string `json:"name"`
	RunID      string `json:"runId"`
	FiredAt    string `json:"firedAt"`
	WorkingDir string `json:"workingDir,omitempty"`
	// Trigger is the event that started the run, so the gate can check it before a session starts.
	Trigger *ScheduleRunTrigger `json:"trigger,omitempty"`
}

// ScheduleHookResult is the outcome of one pre-run gate.
type ScheduleHookResult struct {
	// ExitCode is the command's exit status, or -1 when it did not exit on its own (timeout, start failure).
	ExitCode   int    `json:"exitCode"`
	StdoutTail string `json:"stdoutTail,omitempty"`
	StderrTail string `json:"stderrTail,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Decision   string `json:"decision"` // ScheduleHookRun | ScheduleHookSkip | ScheduleHookBlock
	// Transient marks a blocked gate whose stderr looks like a passing network or rate-limit failure; it stays quiet for up to a day.
	Transient bool `json:"transient,omitempty"`
}

// Quiet reports a silent run that finished without alerting the user.
func (r ScheduleRun) Quiet() bool {
	return r.Silent && !r.Notified && r.Status == ScheduleRunCompleted
}
