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
	HookSessionState    = "session.state"    // the session's state changed, to idle too
	HookHostPressure    = "host.pressure"    // the machine ran short of CPU, memory or disk, the shortage changed, or it ended
	HookHostGC          = "host.gc"          // garbage collection freed disk space

	HookPROpened          = "pr.opened"           // a pull request was opened, or opened again
	HookPRMerged          = "pr.merged"           // a pull request was merged, or a merge request of another forge that a session opened
	HookPRClosed          = "pr.closed"           // a pull request was closed without being merged
	HookPRReviewRequested = "pr.review_requested" // somebody was asked for a review
	HookPRChecksFailed    = "pr.checks_failed"    // checks failed on the newest commit of an open pull request
)

// PullRequestEventTypes lists the events of the watched GitHub repositories (PullRequestEventsConfig).
var PullRequestEventTypes = []string{HookPROpened, HookPRMerged, HookPRClosed, HookPRReviewRequested, HookPRChecksFailed}

// EventWebhookTypes lists every event type of the outbound webhook.
var EventWebhookTypes = append([]string{HookSessionStarted, HookSessionFinished, HookSessionFailed, HookSessionIdle, HookSessionState, HookHostPressure, HookHostGC}, PullRequestEventTypes...)

// Session states of session.state events. Unlike the state buckets of the sidebar they do not depend on what the user has read.
const (
	HookStateRunning      = "running"
	HookStateNeedsInput   = "needs_input"   // a permission or question waits for an answer
	HookStateWaiting      = "waiting"       // between turns, waiting for its subagents, other sessions or a lock
	HookStateWaitingReset = "waiting_reset" // continues by itself when the account's usage limit resets
	HookStateFailed       = "failed"
	HookStateIdle         = "idle"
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
	case SessionWorking(a):
		return HookStateWaiting
	case a.Status == SessionStatusClosed:
		return HookStateClosed
	}
	return HookStateIdle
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
	// Session is set on every session event, and on the event of a pull request when the session it belongs to is known.
	Session *HookSession `json:"session,omitempty"`
	// Turn is set on session.started, session.finished and session.failed. A failure that the control center only learned from the state of a restarted host has none.
	Turn *HookTurn `json:"turn,omitempty"`
	// TaskKey is the task the session is registered for. Only the control center sets it.
	TaskKey string `json:"taskKey,omitempty"`
	// State and PreviousState are set on session.state, session.idle, session.question and session.stuck; PreviousState is empty for a new session.
	State         string `json:"state,omitempty"`
	PreviousState string `json:"previousState,omitempty"`
	// NeedsInputSince is when the oldest open request was made. It is set with the state needs_input.
	NeedsInputSince *time.Time `json:"needsInputSince,omitempty"`
	// Host is set on host.pressure.
	Host *HookHost `json:"host,omitempty"`
	// GC is set on host.gc.
	GC *GCSummary `json:"gc,omitempty"`
	// PullRequest is set on the pr events.
	PullRequest *HookPullRequest `json:"pullRequest,omitempty"`
	// Error says why a host is offline, when known.
	Error string `json:"error,omitempty"`
	// Digest is set on control.digest.
	Digest *ControlDigest `json:"digest,omitempty"`
}

// HookSession identifies the session of an event. It carries no conversation text.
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
