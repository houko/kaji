package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Outbound event webhook: the daemon POSTs what its sessions and its machine do to one configured URL, so whoever manages the sessions does not poll for it.

// Event types of the outbound webhook. The turn events tell how one turn went; session.state and session.idle tell what the session does now, whatever caused it.
const (
	HookSessionStarted  = "session.started"  // a turn started
	HookSessionFinished = "session.finished" // a turn ended without an error, or was stopped
	HookSessionFailed   = "session.failed"   // a turn ended with an error
	HookSessionIdle     = "session.idle"     // the session has nothing left to do: no turn, no queued message and nothing it waits for
	HookSessionState    = "session.state"    // the session's state changed, to done too
	HookSessionProgress = "session.progress" // the session reported its progress, or its to-do list changed
	HookHostPressure    = "host.pressure"    // the machine ran short of CPU, memory or disk, the shortage changed, or it ended
	HookHostGC          = "host.gc"          // garbage collection freed disk space
	HookWorktreeCleanup = "worktree.cleanup" // the worktree of a merged pull request was removed, or stays and why

	HookPROpened          = "pr.opened"           // a pull request was opened, or opened again
	HookPRMerged          = "pr.merged"           // a pull request was merged, or a merge request of another forge that a session opened
	HookPRClosed          = "pr.closed"           // a pull request was closed without being merged
	HookPRReviewRequested = "pr.review_requested" // somebody was asked for a review
	HookPRChecksFailed    = "pr.checks_failed"    // checks failed on the newest commit of an open pull request
	HookPRChecksPassed    = "pr.checks_passed"    // all checks of the newest commit of an open pull request ended, and none failed
	HookPRConflict        = "pr.conflict"         // an open pull request can no longer be merged without solving conflicts
)

// PullRequestEventTypes lists the events of the watched GitHub repositories (PullRequestEventsConfig).
var PullRequestEventTypes = []string{HookPROpened, HookPRMerged, HookPRClosed, HookPRReviewRequested, HookPRChecksFailed, HookPRChecksPassed, HookPRConflict}

// EventWebhookTypes lists every event type of the outbound webhook.
var EventWebhookTypes = slices.Concat([]string{HookSessionCreated, HookSessionStarted, HookSessionFinished, HookSessionFailed, HookSessionIdle, HookSessionState, HookSessionPhase, HookSessionProgress, HookSessionPermission, HookSessionArchived, HookHostPressure, HookHostGC, HookWorktreeCleanup}, PullRequestEventTypes, RolloutEventTypes, FleetEventTypes)

// Session states of session.state events. Unlike the state buckets of the sidebar they do not depend on what the user has read.
const (
	HookStateRunning      = "running"
	HookStateNeedsInput   = "needs_input"   // a permission or question waits for an answer, or the session stopped and said what it needs
	HookStateWaiting      = "waiting"       // between turns, waiting for its subagents, other sessions, a lock or the time of a later message
	HookStateWaitingInput = "waiting_input" // goes on only when someone says so: no message yet, a stopped goal, a limit it reached, a turn that was cut off, or a proposal
	HookStateWaitingReset = "waiting_reset" // continues by itself when the account's usage limit resets
	HookStateFailed       = "failed"
	HookStateDone         = "done"
	HookStateClosed       = "closed"
	HookStateArchived     = "archived"
)

// SessionHookState is the session's state as session.state events report it.
func SessionHookState(a SessionSnapshot) string {
	switch {
	case a.Archived:
		return HookStateArchived
	case SessionNeedsInput(a):
		return HookStateNeedsInput
	case inTurn(a):
		return HookStateRunning
	case a.Status == SessionStatusError && a.UsageLimit.WaitingForReset():
		return HookStateWaitingReset
	case a.Status == SessionStatusError:
		return HookStateFailed
	case a.Status != SessionStatusClosed && a.Progress.NeedsSince() != nil:
		return HookStateNeedsInput
	case SessionWorking(a) || len(a.LaterMessages) > 0:
		return HookStateWaiting
	case waitsForInput(a):
		return HookStateWaitingInput
	case a.Status == SessionStatusClosed:
		return HookStateClosed
	}
	return HookStateDone
}

// waitsForInput reports whether a session without a turn or a failure is not done: someone has to write to it, resume it or decide something first. Nothing has asked the user a question, which is SessionNeedsInput.
func waitsForInput(a SessionSnapshot) bool {
	if a.MoveProposal != nil || len(a.RuleProposals) > 0 {
		return true
	}
	if a.Status == SessionStatusClosed {
		return false
	}
	switch {
	case a.LastSequence == 0, len(a.QueuedMessages) > 0:
		return true
	case a.LastError != "":
		// The turn was cut off, as by a crash of the daemon.
		return true
	case a.Limits != nil && a.Limits.Stop != nil:
		return true
	}
	return a.Goal != nil && (a.Goal.Status == GoalPaused || a.Goal.Status == GoalBlocked || a.Goal.Status == GoalBudgetLimited)
}

// SessionStateFinished reports whether a session in this state has nothing left to do, so that it counts as active no more.
func SessionStateFinished(state string) bool {
	return state == HookStateDone || state == HookStateClosed || state == HookStateArchived
}

// SessionFinish says since when a session is done or closed. It goes once the session has something to do again.
type SessionFinish struct {
	At time.Time `json:"at"`
	// Kept is why the daemon does not archive the session although its time has passed.
	Kept *SessionKept `json:"kept,omitempty"`
	// AutoArchived says that the daemon archived the session because it was finished, rather than someone.
	AutoArchived bool `json:"autoArchived,omitempty"`
}

// SessionKept is the work of a finished session that would be easy to forget once the session is archived.
type SessionKept struct {
	// Cause is KeepUncommitted, KeepUnpushed, KeepOpenPR, KeepUnmerged or KeepGitUnknown.
	Cause WorkspaceCleanupKeepCause `json:"cause"`
	// Commits is set with KeepUnpushed, PullRequest with KeepOpenPR and Branch with KeepUnmerged.
	Commits     int    `json:"commits,omitempty"`
	PullRequest int    `json:"pullRequest,omitempty"`
	Branch      string `json:"branch,omitempty"`
}

// Text says in plain words what the session is kept for.
func (k SessionKept) Text() string {
	switch k.Cause {
	case KeepUncommitted:
		return "uncommitted changes"
	case KeepUnpushed:
		if k.Commits == 1 {
			return "1 commit on no remote"
		}
		return fmt.Sprintf("%d commits on no remote", k.Commits)
	case KeepOpenPR:
		return fmt.Sprintf("pull request #%d is open", k.PullRequest)
	case KeepUnmerged:
		return "branch " + k.Branch + " is not merged"
	case KeepGitUnknown:
		return "git could not be read"
	}
	return string(k.Cause)
}

// DefaultArchiveFinishedAfter applies while archive_finished_after is empty.
const DefaultArchiveFinishedAfter = 24 * time.Hour

// ArchiveFinishedDelay is how long a session stays finished before the daemon archives it, 0 for never.
func (c DaemonConfig) ArchiveFinishedDelay() (time.Duration, error) {
	switch raw := strings.ToLower(strings.TrimSpace(c.ArchiveFinishedAfter)); raw {
	case "":
		return DefaultArchiveFinishedAfter, nil
	case "off", "false", "0":
		return 0, nil
	default:
		d, err := ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("archive_finished_after: %w", err)
		}
		if d < 0 {
			return 0, errors.New("archive_finished_after must be a time such as 24h or 3d, or off")
		}
		return d, nil
	}
}

// SessionHookNeedsInputSince is since when a session in the state needs_input has waited; nil in the other states and when the time is not known.
func SessionHookNeedsInputSince(a SessionSnapshot) *time.Time {
	switch {
	case SessionNeedsInput(a):
		return SessionNeedsInputSince(a)
	case SessionHookState(a) == HookStateNeedsInput:
		return a.Progress.NeedsSince()
	}
	return nil
}

// EventWebhookConfig says where the daemon sends its events. An empty URL sends nothing.
type EventWebhookConfig struct {
	URL string `yaml:"url,omitempty"`
	// Secret signs each delivery as the generic-hmac webhook preset does; without one they are sent unsigned.
	Secret string `yaml:"secret,omitempty"`
	// Events limits the event types sent; empty sends all of them.
	Events []string `yaml:"events,omitempty"`
}

// Wants reports whether events of this type are sent.
func (c EventWebhookConfig) Wants(eventType string) bool {
	return c.URL != "" && (len(c.Events) == 0 || slices.Contains(c.Events, eventType))
}

// Validate rejects a URL the daemon cannot post to and event types it does not have. Its errors leave the URL out, which may hold a credential.
func (c EventWebhookConfig) Validate() error {
	if c.URL != "" {
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("event_webhook.url must be an http or https URL")
		}
	}
	for _, e := range c.Events {
		if !slices.Contains(EventWebhookTypes, e) {
			return fmt.Errorf("unknown event %q in event_webhook.events (expected %s)", e, strings.Join(EventWebhookTypes, ", "))
		}
	}
	return nil
}

// HookEvent is the JSON body of one delivery.
type HookEvent struct {
	// ID stays the same when a delivery is retried.
	ID   string    `json:"id"`
	Type string    `json:"type"`
	Time time.Time `json:"time"`
	// ServerID is the daemon the event is about.
	ServerID string `json:"serverId"`
	// HostName is that daemon's name. Only the control center sets it.
	HostName string `json:"hostName,omitempty"`
	// Sequence counts the events the sending daemon sent since it started; a gap means that events were lost, and a lower number that the daemon restarted.
	Sequence int64 `json:"sequence"`
	// Summary says the event in one plain line.
	Summary string `json:"summary"`
	// Session is set on every session event, and on the event of a pull request when the session it belongs to is known.
	Session *HookSession `json:"session,omitempty"`
	// Turn is set on session.started, session.finished and session.failed. A failure that the control center only learned from the state of a restarted host has none.
	Turn *HookTurn `json:"turn,omitempty"`
	// TaskKey is the task the session is registered for. Only the control center sets it.
	TaskKey string `json:"taskKey,omitempty"`
	// State is set on session.state, session.idle, session.progress, session.question and session.stuck, and PreviousState on the first two and on session.question; PreviousState is empty for a new session.
	State         string `json:"state,omitempty"`
	PreviousState string `json:"previousState,omitempty"`
	// NeedsInputSince is when the oldest open request was made. It is set with the state needs_input.
	NeedsInputSince *time.Time `json:"needsInputSince,omitempty"`
	// Needs is what the session waits for, with the age of each. It is set with the state needs_input, on session.question and session.stuck, and on session.permission_requested, which has that request alone.
	Needs []ControlNeed `json:"needs,omitempty"`
	// PreviousPhase is the phase before the one in Progress, on session.phase.
	PreviousPhase string `json:"previousPhase,omitempty"`
	// Progress is what the session last said about its work. It is set with State when the session said anything.
	Progress *SessionProgress `json:"progress,omitempty"`
	// Stuck says why a session is stuck. It is set on session.stuck.
	Stuck *ControlStuck `json:"stuck,omitempty"`
	// Host is set on host.pressure.
	Host *HookHost `json:"host,omitempty"`
	// GC is set on host.gc.
	GC *GCSummary `json:"gc,omitempty"`
	// Cleanup is set on worktree.cleanup.
	Cleanup *HookCleanup `json:"cleanup,omitempty"`
	// PullRequest is set on the pr events.
	PullRequest *HookPullRequest `json:"pullRequest,omitempty"`
	// Rollout is set on the rollout events and on release.published.
	Rollout *HookRollout `json:"rollout,omitempty"`
	// Budget is set on cloud.budget, beside Cloud, which names the provider.
	Budget *HookBudget `json:"budget,omitempty"`
	// Each of these is set on the events that start with its name; Provider is on host.provider_lost and host.provider_ready.
	Swarm     *HookSwarm     `json:"swarm,omitempty"`
	Placement *HookPlacement `json:"placement,omitempty"`
	Provider  *HookProvider  `json:"provider,omitempty"`
	Cloud     *HookCloud     `json:"cloud,omitempty"`
	Daemon    *HookDaemon    `json:"daemon,omitempty"`
	Auth      *HookAuth      `json:"auth,omitempty"`
	// Test says that nothing happened: somebody asked for a sample with `kaji control test`.
	Test bool `json:"test,omitempty"`
	// Error says why a host is offline, when known.
	Error string `json:"error,omitempty"`
	// Digest is set on control.digest.
	Digest *ControlDigest `json:"digest,omitempty"`
}

// HookCleanup is what became of the worktree of a merged pull request.
type HookCleanup struct {
	WorkspaceID string `json:"workspaceId"`
	Title       string `json:"title,omitempty"`
	Path        string `json:"path"`
	Branch      string `json:"branch,omitempty"`
	// PullRequest is the URL of the pull request.
	PullRequest string `json:"pullRequest,omitempty"`
	// Outcome is removed, kept or failed. Keep is the cause of kept, and Why says it, or the error, in plain words.
	Outcome WorkspaceCleanupOutcome   `json:"outcome"`
	Keep    WorkspaceCleanupKeepCause `json:"keep,omitempty"`
	Why     string                    `json:"why,omitempty"`
	// BranchKept is set when the branch stays although the worktree is gone.
	BranchKept string `json:"branchKept,omitempty"`
	FreedBytes int64  `json:"freedBytes,omitempty"`
}

// HookBudget is what the cloud nodes of a provider cost, in US dollars.
type HookBudget struct {
	SpentUSD  float64 `json:"spentUsd"`
	HourlyUSD float64 `json:"hourlyUsd"`
	DailyUSD  float64 `json:"dailyUsd"`
}

// HookSession identifies the session of an event. It carries no conversation text; what a session writes about its own work is in HookEvent.Progress.
type HookSession struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	// ParentSessionID is the session that started this one as its worker.
	ParentSessionID string `json:"parentSessionId,omitempty"`
	Provider        string `json:"provider"`
	Model           string `json:"model,omitempty"`
	// Repository is the GitHub repository of the session's project as owner/name, and Branch what is checked out in its workspace.
	Repository string `json:"repository,omitempty"`
	Branch     string `json:"branch,omitempty"`
	// PullRequests are the URLs of the change requests the session opened.
	PullRequests []string `json:"pullRequests,omitempty"`
	// Kept is why a finished session is not archived yet.
	Kept *SessionKept `json:"kept,omitempty"`
}

// Outcomes of a turn.
const (
	HookTurnCompleted = "completed"
	HookTurnCanceled  = "canceled"
	HookTurnFailed    = "failed"
)

// HookTurn describes the turn of an event.
type HookTurn struct {
	ID string `json:"id"`
	// Outcome is empty while the turn runs.
	Outcome string `json:"outcome,omitempty"`
	Error   string `json:"error,omitempty"`
	// Continues says that more follows at once: a turn that a queued message or the session's goal starts, or a compaction of the context. A compaction has no events of its own. If nothing comes after it, its end reports the same turn once more, without Continues.
	Continues bool `json:"continues,omitempty"`
}

// PressureNone is the level of a host.pressure event once the shortage is over; the others are PressureWarning and PressureSevere.
const PressureNone = "none"

// HookHost is the machine's load.
type HookHost struct {
	Level string `json:"level"`
	// Pressure says what the machine is short of; nil at level none.
	Pressure *HostPressure `json:"pressure,omitempty"`
	Machine  MachineStatus `json:"machine"`
}

// HookRolloutNode says how a rollout went on one node.
type HookRolloutNode struct {
	Name string `json:"name"`
	// Outcome is rolled, current, skipped, waiting or failed.
	Outcome string `json:"outcome"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// WebhookDelivery tells how the deliveries to a webhook go.
type WebhookDelivery struct {
	// Waiting counts the events that are not delivered yet.
	Waiting int `json:"waiting"`
	// DeliveredAt is when the receiver last accepted an event, nil before the first one since the daemon started.
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
	// Error says why the last attempt failed; empty once one succeeded. It leaves the URL out.
	Error string `json:"error,omitempty"`
}
