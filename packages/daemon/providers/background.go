//go:build !js

package providers

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// BackgroundWorkInput is one provider-reported background item; the session manager assigns start times and stop tokens.
type BackgroundWorkInput struct {
	ID          string
	Kind        string
	Description string
	Command     string
	CanStop     bool
}

// SubagentEventType distinguishes descriptor upserts from child timeline entries.
type SubagentEventType string

const (
	SubagentUpsert   SubagentEventType = "upsert"
	SubagentTimeline SubagentEventType = "timeline"
)

// SubagentEvent reports a provider-native subagent change. Upserts are sticky: empty strings and an empty status keep the stored value, so providers can report what they observe incrementally.
type SubagentEvent struct {
	Type             SubagentEventType
	ID               string
	Title            string
	Description      string
	Status           protocol.ProviderSubagentStatus
	ToolCallID       string
	Cwd              string
	Subtitle         string
	ParentSubagentID string
	// Background reports that the subagent goes on after the turn that started it. It is sticky like the other fields.
	Background bool
	// Item is the child timeline entry for SubagentTimeline events. Entries with the same non-empty ID replace the earlier one (e.g. a tool call moving from running to completed).
	Item *protocol.TimelineItem
}

// BackgroundReporter receives agent-scoped provider state that outlives a single turn: the background work inventory and provider subagents. Unlike EventSink it stays valid between turns, so long-lived provider sessions can keep reporting after a turn ends.
type BackgroundReporter interface {
	// OnBackgroundWork replaces the provider's whole background work contribution for the agent.
	OnBackgroundWork(items []BackgroundWorkInput)
	OnSubagent(ev SubagentEvent)
}

// BackgroundWorkStopper is implemented by providers that can stop an individual background work item.
type BackgroundWorkStopper interface {
	StopBackgroundWork(ctx context.Context, sessionID, itemID string) error
}

// SessionCloser is implemented by providers that keep a long-lived harness session per Kaji session. CloseSession releases the session and everything still running inside it.
type SessionCloser interface {
	CloseSession(sessionID string)
}

// AutonomousTurnStarter is implemented by reporters that accept turns a long-lived harness starts on its own, for example when Claude wakes up to report a finished background task. The returned context is canceled when the user aborts the turn; done must be called exactly once with the turn's outcome. ok is false when the agent cannot take a turn right now.
type AutonomousTurnStarter interface {
	StartAutonomousTurn() (ctx context.Context, sink EventSink, done func(TurnResult, error), ok bool)
}
