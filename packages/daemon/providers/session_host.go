//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrTurnDetached is returned by RunTurn when the daemon let go of a turn that goes on in its worker process: the turn neither ended nor failed, and the next daemon takes it up again.
var ErrTurnDetached = errors.New("the turn continues in its worker process")

// SessionHost runs provider sessions in processes that outlive the daemon.
type SessionHost interface {
	// Wrap returns p, which adapter describes, with its interactive sessions running on the host.
	Wrap(p Provider, adapter Adapter) Provider
	// LiveTurns lists the unsettled turns of a session that survived the previous daemon, oldest first; ok is false when the agent has no such session.
	LiveTurns(agentID string) (turns []LiveTurn, ok bool)
	// HoldsTurn reports whether turnID runs in the host's own process, where it goes on without the daemon.
	HoldsTurn(agentID, turnID string) bool
	// ResumeSession takes a surviving session up again: its events reach req's callbacks from now on. drained is called once everything that happened before was delivered.
	ResumeSession(req TurnRequest, drained func())
	// ResumeTurn takes up req.TurnID of a surviving session: its events so far are delivered to sink from the start, and the call returns when the turn ends.
	ResumeTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error)
	// DiscardTurn drops a surviving turn the daemon no longer knows as running.
	DiscardTurn(agentID, turnID string)
	// Prune ends the surviving sessions of agents that keep refuses.
	Prune(keep func(agentID string) bool)
}

// Adapter describes a provider as data, so that a worker process can build the same one.
type Adapter struct {
	// Kind is a built-in provider kind, "muse" or "acp".
	Kind string                    `json:"kind,omitempty"`
	Conf protocol.ProviderUserConf `json:"conf"`
	// ACP is the agent an "acp" adapter runs.
	ACP *ACPProviderSpec `json:"acp,omitempty"`
	// Home is the daemon's data directory, for an agent that keeps its sessions there.
	Home string `json:"home,omitempty"`
}

// adapterOf describes p; ok is false for a provider that only exists in the daemon, such as the demo.
func adapterOf(p Provider) (a Adapter, ok bool) {
	switch p := p.(type) {
	case *ClaudeProvider:
		return Adapter{Kind: "claude", Conf: p.conf}, true
	case *CodexProvider:
		return Adapter{Kind: "codex", Conf: p.conf}, true
	case *OpenCodeProvider:
		return Adapter{Kind: "opencode", Conf: p.conf}, true
	case *PiRPCProvider:
		return Adapter{Kind: p.spec.ID, Conf: p.conf}, true
	case *KajiProvider:
		return Adapter{Kind: protocol.KajiAgentProviderID, Conf: p.conf, Home: p.home}, true
	case *NSGoBotProvider:
		return Adapter{Kind: protocol.NSGoBotProviderID, Conf: p.conf}, true
	case *MuseProvider:
		return Adapter{Kind: "muse", Conf: p.conf}, true
	case *ACPProvider:
		return Adapter{Kind: "acp", Conf: p.conf, ACP: &p.spec}, true
	}
	return Adapter{}, false
}

// Provider builds the provider a describes.
func (a Adapter) Provider() (Provider, error) {
	switch {
	case a.Kind == "acp" && a.ACP != nil:
		return NewACPProvider(*a.ACP, a.Conf), nil
	case a.Kind == "muse":
		return NewMuseProvider(a.Conf), nil
	}
	if p := builtinProvider(a.Kind, a.Conf, a.Home); p != nil {
		return p, nil
	}
	return nil, fmt.Errorf("unknown provider kind %q", a.Kind)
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
