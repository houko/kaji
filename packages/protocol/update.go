package protocol

import "time"

// Idle-gated daemon updates (Alma's auto-update-idle-restart): clients ask whether the daemon runs work a restart would cut short, and the desktop app asks it to hold new work and settle before it replaces the daemon with its own version.
const (
	MsgDaemonBusyReq  = "daemon.busy.request"
	MsgDaemonBusyResp = "daemon.busy.response"
	// MsgDaemonBusyChanged pushes a DaemonBusy whenever the work that blocks a restart changes.
	MsgDaemonBusyChanged = "daemon.busy.changed"
	// MsgDaemonPrepareRestartReq holds new turns, schedule runs and session moves and answers once the daemon is idle or the deadline passed.
	MsgDaemonPrepareRestartReq  = "daemon.prepare_restart.request"
	MsgDaemonPrepareRestartResp = "daemon.prepare_restart.response"
	// MsgDaemonPrepareRestartCancelReq releases the hold and starts the work that waited for it.
	MsgDaemonPrepareRestartCancelReq  = "daemon.prepare_restart.cancel.request"
	MsgDaemonPrepareRestartCancelResp = "daemon.prepare_restart.cancel.response"
)

// Kinds of DaemonBusyWork.
const (
	BusyWorkTurn     = "turn"
	BusyWorkSchedule = "schedule"
	BusyWorkWorkflow = "workflow"
	BusyWorkMove     = "move"
	BusyWorkKiln     = "kiln"
	BusyWorkOAuth    = "oauth"
	BusyWorkGit      = "git"
	BusyWorkDeploy   = "deploy"
)

// DaemonBusy is the work a daemon restart would cut short. Running turns, counting a session whose subagents outlived its turn as one, schedule runs, workflow runs, session moves, Kiln jobs, OAuth flows, the Git commands of a repository view and deploys block a restart. Terminals and the turns that run in a worker process go on without the daemon, so they are only counted, and so is a schedule or workflow run that waits for such a turn: the next daemon waits on.
type DaemonBusy struct {
	Busy               bool `json:"busy"`
	RunningTurns       int  `json:"runningTurns"`
	PendingPermissions int  `json:"pendingPermissions"`
	RunningSchedules   int  `json:"runningSchedules"`
	RunningWorkflows   int  `json:"runningWorkflows"`
	ActiveMoves        int  `json:"activeMoves"`
	KilnJobs           int  `json:"kilnJobs,omitempty"`
	OAuthFlows         int  `json:"oauthFlows,omitempty"`
	GitCommands        int  `json:"gitCommands,omitempty"`
	Deploys            int  `json:"deploys,omitempty"`
	Terminals          int  `json:"terminals"`
	// DetachedTurns counts the running turns, and the sessions whose subagents outlived their turn, that a restart does not interrupt.
	DetachedTurns int `json:"detachedTurns,omitempty"`
	// Reasons summarizes the blocking work in English for the CLI and logs, e.g. "2 running session turns".
	Reasons []string `json:"reasons,omitempty"`
	// Work lists each blocking item, so a client can name what a forced restart stops.
	Work []DaemonBusyWork `json:"work,omitempty"`
	// PreparingRestart is set while a prepare_restart hold is in effect.
	PreparingRestart bool `json:"preparingRestart,omitempty"`
}

// DaemonBusyWork is one piece of work that blocks a restart.
type DaemonBusyWork struct {
	Kind  string `json:"kind"` // BusyWorkTurn | BusyWorkSchedule | BusyWorkWorkflow | BusyWorkMove | BusyWorkKiln | BusyWorkOAuth | BusyWorkGit | BusyWorkDeploy
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// DaemonPrepareRestartRequest asks the daemon to stop admitting new work and settle before a restart. Deadline bounds the wait; zero waits DefaultPrepareRestartWait, and the daemon never waits longer than MaxPrepareRestartWait.
type DaemonPrepareRestartRequest struct {
	Deadline time.Time `json:"deadline,omitempty"`
}

// Prepare-restart waits.
const (
	DefaultPrepareRestartWait = 2 * time.Minute
	MaxPrepareRestartWait     = 10 * time.Minute
)

// DaemonPrepareRestartResponse reports whether the daemon is idle and holding new work. A daemon that is not ready (still busy at the deadline, or canceled) has already released the hold.
type DaemonPrepareRestartResponse struct {
	Ready bool       `json:"ready"`
	Busy  DaemonBusy `json:"busy"`
}

// UpdateRestartWindowConfig is DaemonConfig.UpdateRestartWindow: how often an update may restart the daemon.
type UpdateRestartWindowConfig struct {
	// MaxPerDay caps the update restarts in a local calendar day; a restart past the cap waits for the next day. 0 uses DefaultUpdateRestartsPerDay.
	MaxPerDay int `json:"maxPerDay" yaml:"max_per_day"`
}

// DefaultUpdateRestartsPerDay is the restart cap when update_restart_window.max_per_day is unset.
const DefaultUpdateRestartsPerDay = 2

// EffectiveMaxPerDay returns MaxPerDay, or DefaultUpdateRestartsPerDay when it is unset or negative.
func (c UpdateRestartWindowConfig) EffectiveMaxPerDay() int {
	if c.MaxPerDay > 0 {
		return c.MaxPerDay
	}
	return DefaultUpdateRestartsPerDay
}

// DefaultAutoUpdateMinutes and MinAutoUpdateMinutes are the default and the shortest interval between two looks for a newer release.
const (
	DefaultAutoUpdateMinutes = 15
	MinAutoUpdateMinutes     = 5
)

// AutoUpdateConfig is DaemonConfig.AutoUpdate.
type AutoUpdateConfig struct {
	Enabled bool `json:"enabled" yaml:"enabled"`
	// IntervalMinutes is the time between two looks for a newer release; 0 uses DefaultAutoUpdateMinutes.
	IntervalMinutes int `json:"intervalMinutes,omitempty" yaml:"interval_minutes,omitempty"`
}

// Interval returns the time between two looks for a newer release, never less than MinAutoUpdateMinutes.
func (c AutoUpdateConfig) Interval() time.Duration {
	if c.IntervalMinutes <= 0 {
		return DefaultAutoUpdateMinutes * time.Minute
	}
	return time.Duration(max(c.IntervalMinutes, MinAutoUpdateMinutes)) * time.Minute
}

// Auto-update states.
const (
	AutoUpdateChecking   = "checking"   // looks for a release because a client asked for it
	AutoUpdateOff        = "off"        // disabled in config.yaml
	AutoUpdatePinned     = "pinned"     // a local build is selected with `kaji daemon swap`
	AutoUpdateCurrent    = "current"    // the newest release runs
	AutoUpdateWaiting    = "waiting"    // work runs that no worker process holds; tried again soon
	AutoUpdateInstalling = "installing" // the newer daemon is downloaded, tried out or taking over
	AutoUpdateFailed     = "failed"     // the newest release did not work here and is skipped
	AutoUpdateError      = "error"      // the look for a release failed; tried again later
)

// AutoUpdateStatus says what a standalone daemon's updater does.
type AutoUpdateStatus struct {
	State     string     `json:"state"`
	Latest    string     `json:"latest,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}
