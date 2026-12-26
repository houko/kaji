package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Control center: one daemon follows the sessions and the machines of its connected hosts over its links to them, keeps a register of the tasks given out, and reports to the webhook of whoever manages the work: what matters at once, and a digest from time to time.

const (
	// MsgControlWatchReq asks a daemon for its events from now on (MsgControlEvent), and for those the caller missed. Every daemon answers it, center or not.
	MsgControlWatchReq  = "control.watch.request"
	MsgControlWatchResp = "control.watch.response"
	MsgControlEvent     = "control.event"
	// MsgControlStatusReq asks the center for the merged state of its hosts and its tasks.
	MsgControlStatusReq  = "control.status.request"
	MsgControlStatusResp = "control.status.response"
	// MsgControlTaskRegisterReq registers a task, and starts a session for it unless its key has one.
	MsgControlTaskRegisterReq  = "control.task.register.request"
	MsgControlTaskRegisterResp = "control.task.register.response"
	// MsgControlSessionsReq asks for everything known of each session: of all hosts from the center, and of its own sessions from any other daemon.
	MsgControlSessionsReq  = "control.sessions.request"
	MsgControlSessionsResp = "control.sessions.response"
	// MsgControlDigestReq reads the digest as it is now, and can send it.
	MsgControlDigestReq  = "control.digest.request"
	MsgControlDigestResp = "control.digest.response"
	// MsgControlTestReq posts a sample event to the webhook and says what the receiver answered.
	MsgControlTestReq  = "control.test.request"
	MsgControlTestResp = "control.test.response"
)

// Event types only the control center sends. control_center.events does not list the last three: two have switches of their own, and the test is sent when asked for.
const (
	HookSessionQuestion = "session.question" // the session waits for a permission or an answer, said that it needs something, or came to a stop and goes on only when somebody says so (HookStateWaitingInput)
	HookHostOffline     = "host.offline"     // the control center lost a host, or never reached it
	HookHostOnline      = "host.online"      // a host reported offline is back
	HookSessionStuck    = "session.stuck"    // the session has waited for an answer for control_center.needs_input_after, or shown no progress for control_center.no_progress_after
	HookControlDigest   = "control.digest"   // the periodic digest, every control_center.digest_interval
	HookControlTest     = "control.test"     // the sample that `kaji control test` sends unless it names another type
)

// ControlEventTypes lists every event type of control_center.events.
var ControlEventTypes = append(slices.Clone(EventWebhookTypes), HookSessionQuestion, HookHostOffline, HookHostOnline)

// DefaultControlEvents are the events sent at once unless control_center.events names others: all but session.state and session.finished, which repeat what the more precise events say.
var DefaultControlEvents = slices.DeleteFunc(slices.Clone(ControlEventTypes), func(e string) bool { return e == HookSessionState || e == HookSessionFinished })

const (
	// DefaultControlDigestInterval applies while control_center.digest_interval is empty.
	DefaultControlDigestInterval = time.Hour
	// MinControlDigestInterval keeps a digest from being a poll.
	MinControlDigestInterval = time.Minute
	// DefaultControlNeedsInputAfter applies while control_center.needs_input_after is empty.
	DefaultControlNeedsInputAfter = 10 * time.Minute
	// MinControlNeedsInputAfter leaves someone the time to answer.
	MinControlNeedsInputAfter = time.Minute
	// DefaultControlNoProgressAfter applies while control_center.no_progress_after is empty.
	DefaultControlNoProgressAfter = 30 * time.Minute
	// MinControlNoProgressAfter leaves a session the time to report.
	MinControlNoProgressAfter = 5 * time.Minute
	// DefaultControlPressureAfter applies while control_center.pressure_after is empty.
	DefaultControlPressureAfter = 5 * time.Minute
	// DefaultControlOfflineAfter applies while control_center.offline_after is empty. A restart or a short network failure stays below it.
	DefaultControlOfflineAfter = 15 * time.Second
)

// ControlCenterConfig makes this daemon the control center of its connected hosts.
type ControlCenterConfig struct {
	Enabled bool `yaml:"enabled,omitempty"`
	// WebhookURL is where the center reports to; without one its state can only be read.
	WebhookURL string `yaml:"webhook_url,omitempty"`
	// Secret signs each delivery as the generic-hmac webhook preset does; without one they are sent unsigned.
	Secret string `yaml:"secret,omitempty"`
	// Events are the event types sent at once; empty means DefaultControlEvents.
	Events []string `yaml:"events,omitempty"`
	// DigestInterval is how often the digest is sent, such as 30m; empty means DefaultControlDigestInterval and off or 0 sends none.
	DigestInterval string `yaml:"digest_interval,omitempty"`
	// DigestUnchanged also sends a digest that says nothing new, as a sign of life. Without it such a digest is left out, unless a session waits for an answer.
	DigestUnchanged bool `yaml:"digest_unchanged,omitempty"`
	// NeedsInputAfter is how long a session waits for an answer before session.stuck is sent; empty means DefaultControlNeedsInputAfter and off or 0 sends none.
	NeedsInputAfter string `yaml:"needs_input_after,omitempty"`
	// NoProgressAfter is how long an unfinished session may go without a progress update before session.stuck is sent; empty means DefaultControlNoProgressAfter and off or 0 sends none.
	NoProgressAfter string `yaml:"no_progress_after,omitempty"`
	// PressureLevel is the least level host.pressure is sent for, warning or severe; empty means severe.
	PressureLevel string `yaml:"pressure_level,omitempty"`
	// PressureAfter is how long a host has to be at that level, or below it again, before host.pressure says so; empty means DefaultControlPressureAfter and 0 at once. A disk that runs low is reported at once whatever it says, and at the level warning too.
	PressureAfter string `yaml:"pressure_after,omitempty"`
	// OfflineAfter is how long a host may be away before host.offline is sent; empty means DefaultControlOfflineAfter and 0 at once.
	OfflineAfter string `yaml:"offline_after,omitempty"`
	// Listen is an additional address, such as 0.0.0.0:6768, that serves the control and status pages and nothing else; empty opens none. It works without Enabled too, for the status page.
	Listen string `yaml:"listen,omitempty"`
}

// Digest is the time between two digests, 0 for none.
func (c ControlCenterConfig) Digest() (time.Duration, error) {
	return controlSwitch("digest_interval", c.DigestInterval, DefaultControlDigestInterval, MinControlDigestInterval)
}

// StuckAfter is how long a session may wait for an answer before session.stuck, 0 for no such event.
func (c ControlCenterConfig) StuckAfter() (time.Duration, error) {
	return controlSwitch("needs_input_after", c.NeedsInputAfter, DefaultControlNeedsInputAfter, MinControlNeedsInputAfter)
}

// ProgressAfter is how long an unfinished session may go without a progress update before session.stuck, 0 for no such event.
func (c ControlCenterConfig) ProgressAfter() (time.Duration, error) {
	return controlSwitch("no_progress_after", c.NoProgressAfter, DefaultControlNoProgressAfter, MinControlNoProgressAfter)
}

// PressureSustain is how long a pressure has to last, or to be over, before it is reported.
func (c ControlCenterConfig) PressureSustain() (time.Duration, error) {
	return controlDelay("pressure_after", c.PressureAfter, DefaultControlPressureAfter)
}

// OfflineGrace is how long a host may be away before it is reported.
func (c ControlCenterConfig) OfflineGrace() (time.Duration, error) {
	return controlDelay("offline_after", c.OfflineAfter, DefaultControlOfflineAfter)
}

// ReportsPressure says whether a host.pressure level is one to report.
func (c ControlCenterConfig) ReportsPressure(level string) bool {
	return level == PressureSevere || level == PressureWarning && c.PressureLevel == PressureWarning
}

// controlSwitch reads a duration that off or 0 switches off.
func controlSwitch(name, raw string, def, least time.Duration) (time.Duration, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "false":
		return 0, nil
	}
	d, err := controlDelay(name, raw, def)
	if err == nil && d != 0 && d < least {
		return 0, fmt.Errorf("control_center.%s must be at least %s, or off", name, least)
	}
	return d, err
}

func controlDelay(name, raw string, def time.Duration) (time.Duration, error) {
	switch strings.TrimSpace(raw) {
	case "":
		return def, nil
	case "0":
		return 0, nil
	}
	d, err := ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("control_center.%s: %w", name, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("control_center.%s must not be negative", name)
	}
	return d, nil
}

// Webhook is the webhook the center sends to; its URL is empty while there is nowhere to send to or the daemon is no center.
func (c ControlCenterConfig) Webhook() EventWebhookConfig {
	if !c.Enabled || c.WebhookURL == "" {
		return EventWebhookConfig{}
	}
	events := c.Events
	if len(events) == 0 {
		events = DefaultControlEvents
	}
	return EventWebhookConfig{URL: c.WebhookURL, Secret: c.Secret, Events: append(slices.Clone(events), HookSessionStuck, HookControlDigest)}
}

// Validate rejects a URL the daemon cannot post to, event types it does not have and an unusable interval. Its errors leave the URL out, which may hold a credential.
func (c ControlCenterConfig) Validate() error {
	if c.WebhookURL != "" {
		u, err := url.Parse(c.WebhookURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("control_center.webhook_url must be an http or https URL")
		}
	}
	for _, e := range c.Events {
		if !slices.Contains(ControlEventTypes, e) {
			return fmt.Errorf("unknown event %q in control_center.events (expected %s)", e, strings.Join(ControlEventTypes, ", "))
		}
	}
	if err := validateListen("control_center.listen", c.Listen); err != nil {
		return err
	}
	if c.PressureLevel != "" && c.PressureLevel != PressureWarning && c.PressureLevel != PressureSevere {
		return fmt.Errorf("control_center.pressure_level must be %s or %s", PressureWarning, PressureSevere)
	}
	for _, read := range []func() (time.Duration, error){c.Digest, c.StuckAfter, c.ProgressAfter, c.PressureSustain, c.OfflineGrace} {
		if _, err := read(); err != nil {
			return err
		}
	}
	return nil
}

// ControlEvent is one entry of a daemon's event log. Epoch names the run of the daemon, and Sequence counts its events in that run.
type ControlEvent struct {
	Epoch    string    `json:"epoch"`
	Sequence int64     `json:"sequence"`
	Event    HookEvent `json:"event"`
}

// HookPromptCut is a prompt that the end of the daemon cut off and that nothing goes on with by itself.
type HookPromptCut struct {
	// At is when the daemon started again.
	At time.Time `json:"at"`
	// Queued is how many prompts wait behind it.
	Queued int `json:"queued"`
}

// ControlSession is a session with its state: one of the HookState constants.
type ControlSession struct {
	HookSession
	State string `json:"state"`
	// NeedsInputSince is when the oldest open request was made, in the state needs_input.
	NeedsInputSince *time.Time `json:"needsInputSince,omitempty"`
	// Requests are the open permission requests and questions.
	Requests []ControlNeed `json:"requests,omitempty"`
	// Cut says that the last restart of its daemon cut its prompt off.
	Cut      *HookPromptCut   `json:"cut,omitempty"`
	Progress *SessionProgress `json:"progress,omitempty"`
	// ProgressAt is the last sign of progress: a report, a change of the to-do list or of the state, or the start of a turn. A daemon too old to say leaves it out.
	ProgressAt *time.Time `json:"progressAt,omitempty"`
}

// WaitingSince is since when the session has waited for somebody: in the state needs_input, or while it works on and has said what it needs. Nil when it does not wait.
func (s ControlSession) WaitingSince() *time.Time {
	switch s.State {
	case HookStateNeedsInput:
		return s.NeedsInputSince
	case HookStateRunning, HookStateWaiting:
		return s.Progress.NeedsSince()
	}
	return nil
}

// ControlNeedsInput is a session that waits for a permission or an answer, or said that it needs something.
type ControlNeedsInput struct {
	Session  HookSession `json:"session"`
	HostID   string      `json:"hostId,omitempty"`
	ServerID string      `json:"serverId,omitempty"`
	HostName string      `json:"hostName"`
	// HostOffline says that this is the last known state.
	HostOffline bool      `json:"hostOffline,omitempty"`
	TaskKey     string    `json:"taskKey,omitempty"`
	Since       time.Time `json:"since"`
	AgeSeconds  int64     `json:"ageSeconds"`
	// Needs is what it waits for, the oldest first. A host of an older version does not tell permission requests and questions.
	Needs []ControlNeed `json:"needs,omitempty"`
	// Stuck says that the session has waited for control_center.needs_input_after.
	Stuck bool `json:"stuck,omitempty"`
}

// ControlWatchRequest names the last event the caller has; both fields are empty when it has none.
type ControlWatchRequest struct {
	Epoch string `json:"epoch,omitempty"`
	After int64  `json:"after,omitempty"`
}

// ControlWatchResponse is the daemon's state at event Sequence.
type ControlWatchResponse struct {
	Epoch    string `json:"epoch"`
	Sequence int64  `json:"sequence"`
	// Sessions are the sessions that are not archived.
	Sessions []ControlSession `json:"sessions"`
	// Load is the last reported pressure; nil when there was none.
	Load *HookHost `json:"load,omitempty"`
	// GC is the last garbage collection that freed space; nil when there was none.
	GC *GCSummary `json:"gc,omitempty"`
	// Resumed says that Missed holds every event after the one the caller has. Otherwise the daemon restarted or no longer has them all, and the caller compares the state instead.
	Resumed bool `json:"resumed,omitempty"`
	// Progress says that the daemon reports the progress of its sessions. One that does not gives no reason to call a session stuck.
	Progress bool           `json:"progress,omitempty"`
	Missed   []ControlEvent `json:"missed,omitempty"`
	// Rollouts are the last rollout events that the daemon has on disk, the oldest first. They survive its restart, which a rollout causes in the middle of its work, and the caller passes over the ones it had.
	Rollouts []HookEvent `json:"rollouts,omitempty"`
}

// ControlHost is one daemon as the control center knows it. While it is offline, its sessions and load are the last known ones.
type ControlHost struct {
	// HostID is the ID of the connected host; empty for the control center's own daemon.
	HostID   string `json:"hostId,omitempty"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	// Version is the version of Kaji that the host runs, or ran when it was last online.
	Version string `json:"version,omitempty"`
	// Error says why the host is offline or reports no events.
	Error    string           `json:"error,omitempty"`
	Sessions []ControlSession `json:"sessions"`
	// Load is set for every host that was online once.
	Load *HookHost `json:"load,omitempty"`
	// Placement says how many sessions run and can start on the host now, or why none can.
	Placement *PlacementHost `json:"placement,omitempty"`
	// GC is the last garbage collection there that freed space.
	GC *GCSummary `json:"gc,omitempty"`
	// Details are the last known ones while the host is offline; nil for a host that has not told any or runs an older version.
	Details *HostDetails `json:"details,omitempty"`
}

// ControlTask is a registered task and what its session does.
type ControlTask struct {
	// Key names the task for whoever gives it out, such as an issue ID.
	Key   string `json:"key"`
	Title string `json:"title,omitempty"`
	// HostID is the connected host of the session; empty for the control center's own daemon.
	HostID    string `json:"hostId,omitempty"`
	ServerID  string `json:"serverId,omitempty"`
	HostName  string `json:"hostName,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	// State is one of the HookState constants, the last known one while the host is offline, and empty when the center does not know it.
	State string `json:"state,omitempty"`
	// HostOffline says that State may be out of date.
	HostOffline bool `json:"hostOffline,omitempty"`
	// Pending says that the start of a session failed halfway or did not report its outcome; registering the task again continues it.
	Pending      bool      `json:"pending,omitempty"`
	RegisteredAt time.Time `json:"registeredAt"`
	// ETA is when the task was said to be done.
	ETA *time.Time `json:"eta,omitempty"`
	// Overdue says that ETA has passed and the session is not done.
	Overdue bool `json:"overdue,omitempty"`
}

// ControlStatus is the merged state after event Sequence of the webhook.
type ControlStatus struct {
	Sequence int64 `json:"sequence"`
	// Webhook says whether the center has a webhook to report to.
	Webhook bool `json:"webhook"`
	// Delivery tells how the deliveries to it go; nil without a webhook.
	Delivery *WebhookDelivery `json:"delivery,omitempty"`
	// NextDigest is when the next digest is sent; nil when none is.
	NextDigest *time.Time    `json:"nextDigest,omitempty"`
	Hosts      []ControlHost `json:"hosts"`
	Tasks      []ControlTask `json:"tasks"`
	// NeedsInput lists the sessions that wait for an answer, registered as a task or not, the longest wait first.
	NeedsInput []ControlNeedsInput `json:"needsInput"`
	// Repositories are the GitHub repositories whose pull requests are watched.
	Repositories []WatchedRepository `json:"repositories,omitempty"`
	// Rollout is the newest version on its way to the hosts, and where it is live by now.
	Rollout *HookRollout `json:"rollout,omitempty"`
	// GitHubHook is the receiver of GitHub's webhooks; nil when none is configured.
	GitHubHook *GitHubHookStatus `json:"gitHubHook,omitempty"`
}

// ControlDigest sums up the tasks and the hosts.
type ControlDigest struct {
	// Tasks are the registered tasks whose session is not archived.
	Tasks []ControlTask       `json:"tasks"`
	Hosts []ControlDigestHost `json:"hosts"`
	// NeedsInput lists the sessions that wait for an answer, registered as a task or not, the longest wait first.
	NeedsInput []ControlNeedsInput `json:"needsInput"`
	// Sessions has the sessions in the same shape as control.sessions.response, apart from those that finished more than a day ago, which FinishedEarlier counts.
	Sessions        []ControlSessionReport `json:"sessions"`
	FinishedEarlier int                    `json:"finishedEarlier,omitempty"`
	// PullRequests are the events of pull requests since the last periodic digest, the oldest first.
	PullRequests []ControlPullRequestEvent `json:"pullRequests,omitempty"`
	// Rollout is the newest version on its way to the hosts, and where it is live by now.
	Rollout *HookRollout `json:"rollout,omitempty"`
}

// ControlDigestHost sums up one host.
type ControlDigestHost struct {
	HostID   string `json:"hostId,omitempty"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	Version  string `json:"version,omitempty"`
	Error    string `json:"error,omitempty"`
	// Sessions counts the host's sessions by state, registered as a task or not. Finished ones are left out.
	Sessions map[string]int `json:"sessions"`
	// Load, Placement and Details are those of ControlHost.
	Load      *HookHost      `json:"load,omitempty"`
	Placement *PlacementHost `json:"placement,omitempty"`
	// GC is the last garbage collection there that freed space.
	GC      *GCSummary   `json:"gc,omitempty"`
	Details *HostDetails `json:"details,omitempty"`
}

// ControlDigestRequest reads the digest.
type ControlDigestRequest struct {
	// Send also posts it to the webhook, without changing when the next one is due.
	Send bool `json:"send,omitempty"`
}

// ControlTestRequest asks for a sample event.
type ControlTestRequest struct {
	// Type is the event to send a sample of; empty means HookControlTest.
	Type string `json:"type,omitempty"`
}

// ControlTestResponse is what became of the sample.
type ControlTestResponse struct {
	Event HookEvent `json:"event"`
	// Status is the HTTP status the receiver answered with, 0 when it did not answer.
	Status         int   `json:"status,omitempty"`
	DurationMillis int64 `json:"durationMillis"`
	// Error says why the sample was not accepted.
	Error string `json:"error,omitempty"`
	// LeftOut says that control_center.events leaves real events of this type out.
	LeftOut bool `json:"leftOut,omitempty"`
}

// ControlTestTypes lists the events that `kaji control test` has samples of.
var ControlTestTypes = append(slices.Clone(ControlEventTypes), HookSessionStuck, HookControlTest)

// ControlTaskRegisterRequest registers a task under Key. It names either the session that works on it or the workspace to create for it.
type ControlTaskRegisterRequest struct {
	Key   string     `json:"key"`
	Title string     `json:"title,omitempty"`
	ETA   *time.Time `json:"eta,omitempty"`
	// SessionID binds a session of the center or of one of its hosts.
	SessionID string `json:"sessionId,omitempty"`
	// Workspace starts a session, as workspace.create.request does; Placement in it lets the daemon choose the host. The center sets its idempotency key.
	Workspace *CreateWorkspaceRequest `json:"workspace,omitempty"`
	// Override gives the task to a new session although it has one. The earlier session goes on.
	Override bool `json:"override,omitempty"`
}

// ControlTaskRegisterResponse is the registered task.
type ControlTaskRegisterResponse struct {
	Task ControlTask `json:"task"`
	// Existing says that the task had a session already and nothing was started.
	Existing bool `json:"existing,omitempty"`
}

// maxControlTaskKey bounds a task key, in characters.
const maxControlTaskKey = 200

// NormalizeControlTaskKey trims a task key and rejects one that cannot name a task.
func NormalizeControlTaskKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	switch {
	case key == "":
		return "", errors.New("a task key is required")
	case utf8.RuneCountInString(key) > maxControlTaskKey:
		return "", fmt.Errorf("the task key is longer than %d characters", maxControlTaskKey)
	case strings.ContainsFunc(key, unicode.IsControl):
		return "", errors.New("the task key contains control characters")
	}
	return key, nil
}
