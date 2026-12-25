package protocol

import "time"

// Timeline sync and owned-subscription RPCs (Paseo docs/timeline-sync.md, docs/protocol-compatibility.md).
const (
	MsgTimelineSetSubscriptionReq       = "agent.timeline.set_subscription.request"
	MsgTimelineSetSubscriptionResp      = "agent.timeline.set_subscription.response"
	MsgSessionEventsSetSubscriptionReq  = "session.events.set_subscription.request"
	MsgSessionEventsSetSubscriptionResp = "session.events.set_subscription.response"
	MsgTimelineListPromptsReq           = "agent.timeline.list_prompts.request"
	MsgTimelineListPromptsResp          = "agent.timeline.list_prompts.response"
	// MsgHookActivityEvent is pushed when `kaji hooks` reports terminal or agent activity.
	MsgHookActivityEvent = "hook_activity"
)

// TimelineDirection selects which page of an agent timeline a fetch reads.
type TimelineDirection string

const (
	// TimelineDirectionTail reads the latest rows.
	TimelineDirectionTail TimelineDirection = "tail"
	// TimelineDirectionBefore reads rows older than the cursor.
	TimelineDirectionBefore TimelineDirection = "before"
	// TimelineDirectionAfter reads rows newer than the cursor, for catch-up.
	TimelineDirectionAfter TimelineDirection = "after"
)

// DefaultTimelinePageSize is the soft item target for a tail or backward page.
const DefaultTimelinePageSize = 40

// TimelineCursor is a position in an agent timeline: the timeline epoch and a row sequence.
type TimelineCursor struct {
	Epoch int   `json:"epoch"`
	Seq   int64 `json:"seq"`
}

// TimelineFreshness answers a subscription's cursor check.
type TimelineFreshness string

const (
	// TimelineCurrent means the agent is loaded, the epoch matches and the cursor is at the head.
	TimelineCurrent TimelineFreshness = "current"
	// TimelineBehind means the client must run a bounded catch-up.
	TimelineBehind TimelineFreshness = "behind"
)

// SetTimelineSubscriptionRequest attaches the socket to live agent_stream delivery for AgentIDs. Cursors optionally carry the client's position per agent for a freshness check.
type SetTimelineSubscriptionRequest struct {
	AgentIDs []string                  `json:"agentIds"`
	Cursors  map[string]TimelineCursor `json:"cursors,omitempty"`
}

// SetTimelineSubscriptionResponse names the new subscription and answers each cursor.
type SetTimelineSubscriptionResponse struct {
	SubscriptionID string                       `json:"subscriptionId"`
	AgentIDs       []string                     `json:"agentIds"`
	Timelines      map[string]TimelineFreshness `json:"timelines,omitempty"`
	// Agents carries the snapshot of each agent answered current, which gets no timeline fetch to refresh it.
	Agents map[string]AgentSnapshot `json:"agents,omitempty"`
}

// SetSessionEventsSubscriptionRequest opts the socket into the listed SubscribableSessionEvents.
type SetSessionEventsSubscriptionRequest struct {
	Events []string `json:"events"`
}

// SetSessionEventsSubscriptionResponse names the new subscription.
type SetSessionEventsSubscriptionResponse struct {
	SubscriptionID string `json:"subscriptionId"`
}

// SubscriptionReleaseRequest ends a subscription created on the same socket.
type SubscriptionReleaseRequest struct {
	SubscriptionID string `json:"subscriptionId"`
}

// SubscriptionReleaseResponse confirms the release; Released is false when the socket held no such subscription.
type SubscriptionReleaseResponse struct {
	SubscriptionID string `json:"subscriptionId"`
	Released       bool   `json:"released"`
	OK             bool   `json:"ok"`
}

// ListTimelinePromptsRequest lists an agent's human prompts for jumping through its history.
type ListTimelinePromptsRequest struct {
	AgentID string `json:"agentId"`
}

// TimelinePrompt is one active user message in an agent timeline.
type TimelinePrompt struct {
	Seq       int64     `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Preview   string    `json:"preview"`
}

// ListTimelinePromptsResponse lists prompts oldest first.
type ListTimelinePromptsResponse struct {
	AgentID string           `json:"agentId"`
	Epoch   int              `json:"epoch"`
	Prompts []TimelinePrompt `json:"prompts"`
}

// SubscribableSessionEvents are the push events a socket advertising ClientCapabilities.OwnedSubscriptions receives only after opting in through session.events.set_subscription. Directory events (projects aside: workspaces, labels, agent snapshots, deletions) and browser commands always reach every socket; agent_stream follows agent.timeline.set_subscription.
var SubscribableSessionEvents = []string{
	MsgProjectUpdateEvent,
	MsgTerminalUpdateEvent,
	MsgScriptUpdateEvent,
	MsgCheckoutStatusEvent,
	MsgScheduleUpdateEvent,
	MsgScheduleRuntimeSnapshot,
	MsgWorkflowUpdateEvent,
	MsgHookActivityEvent,
}

// IsSubscribableSessionEvent reports whether eventType is gated by session.events.set_subscription.
func IsSubscribableSessionEvent(eventType string) bool {
	switch eventType {
	case MsgProjectUpdateEvent,
		MsgTerminalUpdateEvent,
		MsgScriptUpdateEvent,
		MsgCheckoutStatusEvent,
		MsgScheduleUpdateEvent,
		MsgScheduleRuntimeSnapshot,
		MsgWorkflowUpdateEvent,
		MsgHookActivityEvent:
		return true
	}
	return false
}
