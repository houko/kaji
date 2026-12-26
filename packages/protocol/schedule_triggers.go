package protocol

import (
	"strconv"
	"strings"
	"time"
)

// Inbound webhook endpoints (Cindy's schedule webhook triggers, T3 Code's workflow hooks): a sender POSTs to WebhookPathPrefix + endpoint id, the daemon verifies the delivery and starts the schedule or workflow the endpoint dispatches to.
const (
	MsgScheduleHooksReq       = "schedule.hooks.list.request"
	MsgScheduleHooksResp      = "schedule.hooks.list.response"
	MsgScheduleHookSecretReq  = "schedule.hooks.secret.request"
	MsgScheduleHookSecretResp = "schedule.hooks.secret.response"
)

// WebhookPathPrefix is the daemon HTTP route that receives webhook deliveries; the endpoint id follows it.
const WebhookPathPrefix = "/hooks/schedules/"

// Webhook presets describe how a sender signs its deliveries and where the event fields are (pkg/daemon/schedule/webhook.go).
const (
	WebhookPresetGitHub      = "github"
	WebhookPresetGitLabToken = "gitlab-token"
	WebhookPresetGenericHMAC = "generic-hmac"
)

// WebhookPresets lists the supported presets in display order.
var WebhookPresets = []string{WebhookPresetGitHub, WebhookPresetGitLabToken, WebhookPresetGenericHMAC}

// ValidWebhookPreset reports whether id names a supported preset.
func ValidWebhookPreset(id string) bool {
	for _, p := range WebhookPresets {
		if p == id {
			return true
		}
	}
	return false
}

// WebhookPresetLabel is the sender's product name, which is not translated.
func WebhookPresetLabel(id string) string {
	switch id {
	case WebhookPresetGitHub:
		return "GitHub"
	case WebhookPresetGitLabToken:
		return "GitLab"
	case WebhookPresetGenericHMAC:
		return "HMAC"
	}
	return id
}

// WebhookMaxRunsLimit caps ScheduleWebhookTrigger.MaxRuns.
const WebhookMaxRunsLimit = 1000

// ScheduleWebhookTrigger starts a schedule when a verified webhook delivery arrives. It works alongside the cadence, or alone when the schedule has neither a cron expression nor an interval.
type ScheduleWebhookTrigger struct {
	// EndpointID routes WebhookPathPrefix + EndpointID to this schedule. The daemon generates it; the signing secret is stored with the endpoint, never in the schedule.
	EndpointID string `json:"endpointId,omitempty"`
	Preset     string `json:"preset"`
	// Events limits the trigger to these events, each "event" or "event.action" (e.g. pull_request.opened); empty accepts every event.
	Events []string `json:"events,omitempty"`
	// MaxRuns is a circuit breaker (1-1000): the schedule pauses itself once this many webhook runs started since it was last resumed. 0 means no limit.
	MaxRuns int `json:"maxRuns,omitempty"`
	// Dispatched counts the webhook runs started since the schedule was last resumed; the daemon owns it.
	Dispatched int `json:"dispatched,omitempty"`
}

// Change request changes a PR trigger can wait for (Cindy's PrChange).
const (
	PRChangeAny    = "any"
	PRChangeMerged = "merged"
	PRChangeReview = "review"
	PRChangeCI     = "ci"
)

// PRChanges lists the PR trigger changes in display order.
var PRChanges = []string{PRChangeAny, PRChangeMerged, PRChangeReview, PRChangeCI}

// SchedulePRTrigger starts a schedule when a pull or merge request changes in the chosen way: any change, a merge, review activity, or CI results.
type SchedulePRTrigger struct {
	URL    string `json:"url"`
	Change string `json:"change"`
}

// Sources of an event-started run.
const (
	ScheduleTriggerWebhook = "webhook"
	ScheduleTriggerPR      = "pr"
)

// ScheduleRunTrigger is the flat metadata of the event that started a run. Request bodies are never stored: the run's session fetches details itself.
type ScheduleRunTrigger struct {
	Source     string    `json:"source"` // ScheduleTriggerWebhook | ScheduleTriggerPR
	Event      string    `json:"event,omitempty"`
	Action     string    `json:"action,omitempty"`
	DeliveryID string    `json:"deliveryId,omitempty"`
	Repository string    `json:"repository,omitempty"`
	Number     int       `json:"number,omitempty"`
	Sender     string    `json:"sender,omitempty"`
	HeadSha    string    `json:"headSha,omitempty"`
	URL        string    `json:"url,omitempty"`
	ReceivedAt time.Time `json:"receivedAt"`
}

// Name is the event as filters name it: "event" or "event.action".
func (t ScheduleRunTrigger) Name() string {
	if t.Action == "" {
		return t.Event
	}
	return t.Event + "." + t.Action
}

// Label renders the trigger compactly, e.g. "pull_request.opened · owner/repo #42".
func (t ScheduleRunTrigger) Label() string {
	parts := []string{}
	if n := t.Name(); n != "" {
		parts = append(parts, n)
	}
	if t.Repository != "" {
		repo := t.Repository
		if t.Number > 0 {
			repo += " #" + strconv.Itoa(t.Number)
		}
		parts = append(parts, repo)
	}
	return strings.Join(parts, " · ")
}

// WebhookEventMatches reports whether an event passes a trigger's filters: each filter names an event, or an event and action as "event.action". No filters accept every event.
func WebhookEventMatches(filters []string, event, action string) bool {
	if len(filters) == 0 {
		return true
	}
	for _, f := range filters {
		if f == event || (action != "" && f == event+"."+action) {
			return true
		}
	}
	return false
}

// EventOnly reports a schedule without a cron expression, interval or time: it runs only when a trigger fires or it is run by hand.
func (s Schedule) EventOnly() bool {
	return s.EveryMs <= 0 && s.At == nil && strings.TrimSpace(s.Cron) == ""
}

// HasTrigger reports whether a webhook or PR trigger can start the schedule.
func (s Schedule) HasTrigger() bool { return s.Webhook != nil || s.PRTrigger != nil }

// Webhook endpoint targets.
const (
	WebhookTargetSchedule = "schedule"
	WebhookTargetWorkflow = "workflow"
)

// WebhookEndpoint is one inbound webhook endpoint as clients see it; the secret is never included.
type WebhookEndpoint struct {
	ID         string   `json:"id"`
	TargetKind string   `json:"targetKind"` // WebhookTargetSchedule | WebhookTargetWorkflow
	TargetID   string   `json:"targetId"`
	TargetName string   `json:"targetName,omitempty"`
	Preset     string   `json:"preset"`
	Events     []string `json:"events,omitempty"`
	Path       string   `json:"path"`
	// LocalURL reaches the daemon's own listener; PublicURL goes through a running tunnel of the daemon, when one is open.
	LocalURL  string `json:"localUrl"`
	PublicURL string `json:"publicUrl,omitempty"`
	// SecretRevealed is set once the signing secret was shown; after that only rotating it shows a new one.
	SecretRevealed bool       `json:"secretRevealed"`
	CreatedAt      time.Time  `json:"createdAt"`
	LastDeliveryAt *time.Time `json:"lastDeliveryAt,omitempty"`
}

// URL is the address a sender should use: the public one when the daemon is exposed, else the local one.
func (e WebhookEndpoint) URL() string {
	if e.PublicURL != "" {
		return e.PublicURL
	}
	return e.LocalURL
}

// WebhookSecretRequest shows an endpoint's signing secret, which works once, or rotates it to a new one that is shown instead.
type WebhookSecretRequest struct {
	EndpointID string `json:"endpointId"`
	Rotate     bool   `json:"rotate,omitempty"`
}

// WebhookSecret is the plaintext signing secret of an endpoint.
type WebhookSecret struct {
	EndpointID string `json:"endpointId"`
	Secret     string `json:"secret"`
}

// Outcomes of one webhook delivery, returned to the sender as {"result": ...}.
const (
	WebhookResultQueued    = "queued"
	WebhookResultDuplicate = "duplicate"
	WebhookResultFiltered  = "filtered"
	WebhookResultIgnored   = "ignored"
	WebhookResultPing      = "ping"
)

// WorkflowWebhookTriggerPrefix starts a workflow trigger fired by webhook deliveries: "webhook:<preset>" or "webhook:<preset>:<event>,<event>".
const WorkflowWebhookTriggerPrefix = "webhook:"

// ParseWorkflowWebhookTrigger reads a workflow's "webhook:<preset>[:<event>,...]" trigger; ok is false for other triggers and unknown presets.
func ParseWorkflowWebhookTrigger(trigger string) (preset string, events []string, ok bool) {
	t := strings.TrimSpace(trigger)
	if len(t) < len(WorkflowWebhookTriggerPrefix) || !strings.EqualFold(t[:len(WorkflowWebhookTriggerPrefix)], WorkflowWebhookTriggerPrefix) {
		return "", nil, false
	}
	preset, rest, _ := strings.Cut(t[len(WorkflowWebhookTriggerPrefix):], ":")
	preset = strings.ToLower(strings.TrimSpace(preset))
	if !ValidWebhookPreset(preset) {
		return "", nil, false
	}
	for _, e := range strings.Split(rest, ",") {
		if e = strings.TrimSpace(e); e != "" {
			events = append(events, e)
		}
	}
	return preset, events, true
}
