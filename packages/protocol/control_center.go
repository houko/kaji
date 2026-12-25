package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Control center: every daemon records what its agents and its machine do, and the daemon that has the others as connected hosts merges those events over its links to them. The one that has a webhook set posts the merged events to it, so whoever manages the agents neither polls nor deals with each daemon.

const (
	// MsgControlWatchReq asks a daemon for its events from now on (MsgControlEvent), and for those the caller missed.
	MsgControlWatchReq  = "control.watch.request"
	MsgControlWatchResp = "control.watch.response"
	MsgControlEvent     = "control.event"
	// MsgControlStatusReq asks for the merged state of this daemon and its connected hosts.
	MsgControlStatusReq  = "control.status.request"
	MsgControlStatusResp = "control.status.response"
)

// Event types of the control center. The turn events tell how one turn went; agent.state and agent.idle tell what the agent does now, whatever caused it.
const (
	HookAgentStarted  = "agent.started"  // a turn started
	HookAgentFinished = "agent.finished" // a turn ended without an error, or was stopped
	HookAgentFailed   = "agent.failed"   // a turn ended with an error
	HookAgentIdle     = "agent.idle"     // the agent has nothing left to do: no turn, no queued message and nothing it waits for
	HookAgentState    = "agent.state"    // the agent's state changed, to idle too
	HookHostPressure  = "host.pressure"  // the machine ran short of CPU, memory or disk, the shortage changed, or it ended
	HookHostOffline   = "host.offline"   // the control center lost a daemon, or never reached it
	HookHostOnline    = "host.online"    // a daemon reported offline is back
)

// HookEventTypes lists every event type of the control center.
var HookEventTypes = []string{HookAgentStarted, HookAgentFinished, HookAgentFailed, HookAgentIdle, HookAgentState, HookHostPressure, HookHostOffline, HookHostOnline}

// Agent states of agent.state events. Unlike the state buckets of the sidebar they do not depend on what the user has read.
const (
	HookStateRunning      = "running"
	HookStateNeedsInput   = "needs_input"   // a permission or question waits for an answer
	HookStateWaiting      = "waiting"       // between turns, waiting for its subagents, other agents or a lock
	HookStateWaitingReset = "waiting_reset" // continues by itself when the account's usage limit resets
	HookStateFailed       = "failed"
	HookStateIdle         = "idle"
	HookStateClosed       = "closed"
	HookStateArchived     = "archived" // or deleted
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

// ControlCenterConfig says where the control center sends the merged events. Only the daemon that is the center sets it; an empty URL sends nothing.
type ControlCenterConfig struct {
	WebhookURL string `yaml:"webhook_url,omitempty"`
	// Secret signs each delivery as the generic-hmac webhook preset does; without one they are sent unsigned.
	Secret string `yaml:"secret,omitempty"`
	// Events limits the event types sent; empty sends all of them.
	Events []string `yaml:"events,omitempty"`
}

// Wants reports whether events of this type are sent.
func (c ControlCenterConfig) Wants(eventType string) bool {
	return c.WebhookURL != "" && (len(c.Events) == 0 || slices.Contains(c.Events, eventType))
}

// Validate rejects a URL the daemon cannot post to and event types it does not have. Its errors leave the URL out, which may hold a credential.
func (c ControlCenterConfig) Validate() error {
	if c.WebhookURL != "" {
		u, err := url.Parse(c.WebhookURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("control_center.webhook_url must be an http or https URL")
		}
	}
	for _, e := range c.Events {
		if !slices.Contains(HookEventTypes, e) {
			return fmt.Errorf("unknown event %q in control_center.events (expected %s)", e, strings.Join(HookEventTypes, ", "))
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
	// ServerID and HostName are the daemon the event is about.
	ServerID string `json:"serverId"`
	HostName string `json:"hostName"`
	// Sequence counts the events of all daemons that the control center sent since it started; a gap means that events were lost, and a lower number that the center restarted.
	Sequence int64 `json:"sequence"`
	// Agent is set on every agent event.
	Agent *HookAgent `json:"agent,omitempty"`
	// Turn is set on agent.started, agent.finished and agent.failed.
	Turn *HookTurn `json:"turn,omitempty"`
	// State and PreviousState are set on agent.state and agent.idle; PreviousState is empty for a new agent.
	State         string `json:"state,omitempty"`
	PreviousState string `json:"previousState,omitempty"`
	// Load is set on host.pressure.
	Load *HookLoad `json:"load,omitempty"`
	// Error says why a daemon is offline, when known.
	Error string `json:"error,omitempty"`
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

// HookLoad is the machine's load.
type HookLoad struct {
	Level string `json:"level"`
	// Pressure says what the machine is short of; nil at level none.
	Pressure *HostPressure  `json:"pressure,omitempty"`
	Machine  *MachineStatus `json:"machine,omitempty"`
}

// ControlEvent is one entry of a daemon's event log. Epoch names the run of the daemon, and Sequence counts its events in that run.
type ControlEvent struct {
	Epoch    string    `json:"epoch"`
	Sequence int64     `json:"sequence"`
	Event    HookEvent `json:"event"`
}

// ControlAgent is an agent with its state.
type ControlAgent struct {
	HookAgent
	State string `json:"state"`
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
	// Agents are the agents that are not archived.
	Agents []ControlAgent `json:"agents"`
	// Load is the last reported pressure; nil when there was none.
	Load *HookLoad `json:"load,omitempty"`
	// Resumed says that Missed holds every event after the one the caller has. Otherwise the daemon restarted or no longer has them all, and the caller compares the state instead.
	Resumed bool           `json:"resumed,omitempty"`
	Missed  []ControlEvent `json:"missed,omitempty"`
}

// ControlHost is one daemon as the control center knows it. While it is offline, its agents and load are the last known ones.
type ControlHost struct {
	// HostID is the ID of the connected host; empty for the control center's own daemon.
	HostID   string `json:"hostId,omitempty"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	// Error says why the daemon is offline or reports no events.
	Error  string         `json:"error,omitempty"`
	Agents []ControlAgent `json:"agents"`
	Load   *HookLoad      `json:"load,omitempty"`
}

// ControlStatus is the merged state after event Sequence of the webhook.
type ControlStatus struct {
	Sequence int64         `json:"sequence"`
	Hosts    []ControlHost `json:"hosts"`
}
