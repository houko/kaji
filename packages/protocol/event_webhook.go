package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Outbound event webhook: the daemon POSTs what its agents and its machine do to one configured URL, so whoever manages the agents does not poll for it.

// Event types of the outbound webhook. The turn events tell how one turn went; agent.state and agent.idle tell what the agent does now, whatever caused it.
const (
	HookAgentStarted  = "agent.started"  // a turn started
	HookAgentFinished = "agent.finished" // a turn ended without an error, or was stopped
	HookAgentFailed   = "agent.failed"   // a turn ended with an error
	HookAgentIdle     = "agent.idle"     // the agent has nothing left to do: no turn, no queued message and nothing it waits for
	HookAgentState    = "agent.state"    // the agent's state changed, to idle too
	HookHostPressure  = "host.pressure"  // the machine ran short of CPU, memory or disk, the shortage changed, or it ended
)

// EventWebhookTypes lists every event type of the outbound webhook.
var EventWebhookTypes = []string{HookAgentStarted, HookAgentFinished, HookAgentFailed, HookAgentIdle, HookAgentState, HookHostPressure}

// Agent states of agent.state events. Unlike the state buckets of the sidebar they do not depend on what the user has read.
const (
	HookStateRunning      = "running"
	HookStateNeedsInput   = "needs_input"   // a permission or question waits for an answer
	HookStateWaiting      = "waiting"       // between turns, waiting for its subagents, other agents or a lock
	HookStateWaitingReset = "waiting_reset" // continues by itself when the account's usage limit resets
	HookStateFailed       = "failed"
	HookStateIdle         = "idle"
	HookStateClosed       = "closed"
	HookStateArchived     = "archived"
)

// AgentHookState is the agent's state as agent.state events report it.
func AgentHookState(a AgentSnapshot) string {
	switch {
	case a.Archived:
		return HookStateArchived
	case AgentNeedsInput(a):
		return HookStateNeedsInput
	case inTurn(a):
		return HookStateRunning
	case a.Status == AgentStatusError && a.UsageLimit.WaitingForReset():
		return HookStateWaitingReset
	case a.Status == AgentStatusError:
		return HookStateFailed
	case AgentWorking(a):
		return HookStateWaiting
	case a.Status == AgentStatusClosed:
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
	// ServerID is the daemon that sent the event.
	ServerID string `json:"serverId"`
	// Sequence counts the events since the daemon started; a gap means that events were lost, and a lower number that the daemon restarted.
	Sequence int64 `json:"sequence"`
	// Agent is set on every agent event.
	Agent *HookAgent `json:"agent,omitempty"`
	// Turn is set on agent.started, agent.finished and agent.failed.
	Turn *HookTurn `json:"turn,omitempty"`
	// State and PreviousState are set on agent.state and agent.idle; PreviousState is empty for a new agent.
	State         string `json:"state,omitempty"`
	PreviousState string `json:"previousState,omitempty"`
	// Host is set on host.pressure.
	Host *HookHost `json:"host,omitempty"`
}

// HookAgent identifies the agent of an event. It carries no conversation text.
type HookAgent struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	// ParentAgentID is the agent that started this one as its worker.
	ParentAgentID string `json:"parentAgentId,omitempty"`
	Provider      string `json:"provider"`
	Model         string `json:"model,omitempty"`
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
	// Continues says that a queued message or the agent's goal starts another turn at once.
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
