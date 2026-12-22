//go:build !js

package providers

import (
	"context"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrTurnDetached is returned by RunTurn when the daemon let go of a turn that goes on in its worker process: the turn neither ended nor failed, and the next daemon takes it up again.
var ErrTurnDetached = errors.New("the turn continues in its worker process")

// SessionHost runs provider sessions in processes that outlive the daemon.
type SessionHost interface {
	// Wrap returns claude with its interactive sessions running on the host.
	Wrap(claude *ClaudeProvider, conf protocol.ProviderUserConf) Provider
	// LiveTurns lists the unsettled turns of a session that survived the previous daemon, oldest first; ok is false when the agent has no such session.
	LiveTurns(agentID string) (turns []LiveTurn, ok bool)
	// ResumeSession takes a surviving session up again: its events reach req's callbacks from now on. drained is called once everything that happened before was delivered.
	ResumeSession(req TurnRequest, drained func())
	// ResumeTurn takes up req.TurnID of a surviving session: its events so far are delivered to sink from the start, and the call returns when the turn ends.
	ResumeTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error)
	// DiscardTurn drops a surviving turn the daemon no longer knows as running.
	DiscardTurn(agentID, turnID string)
	// Prune ends the surviving sessions of agents that keep refuses.
	Prune(keep func(agentID string) bool)
}

// LiveTurn is one unsettled turn of a surviving session.
type LiveTurn struct {
	ID string
	// Autonomous marks a turn the harness started on its own; it is announced through the session's reporter instead of being resumed.
	Autonomous bool
}

// AutonomousTurnResumer is implemented by reporters that accept an autonomous turn under an ID its worker chose, so that the same turn can be taken up again after a daemon restart.
type AutonomousTurnResumer interface {
	ResumeAutonomousTurn(turnID string) (ctx context.Context, sink EventSink, done func(TurnResult, error), ok bool)
}
