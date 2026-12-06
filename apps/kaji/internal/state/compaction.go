package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/packages/protocol"
)

// CompactionState is the client side of native context compaction: the agent whose provider could not compact, for which the chat offers a fresh start with a chat-history handoff instead.
type CompactionState struct {
	// HandoffOffer is the agent /compact found unable to compact natively; the offer is open while it is set.
	HandoffOffer *core.Signal[string]
}

func newCompactionState(cx *core.Scope) *CompactionState {
	return &CompactionState{HandoffOffer: core.NewSignal(cx, "")}
}

// CompactAgent asks the daemon to compact the agent's provider context with optional instructions; a busy agent compacts once its turn ends. A provider that cannot compact natively opens the handoff offer instead.
func (s *AppState) CompactAgent(agentID, instructions string) {
	cl := s.Client()
	if cl == nil || agentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := cl.CompactAgent(ctx, protocol.AgentCompactRequest{AgentID: agentID, Instructions: instructions})
		s.Scope.Post(func() {
			switch {
			case err != nil:
				s.NotifyError(err.Error())
			case resp.Unsupported:
				s.Compaction.HandoffOffer.Set(agentID)
			default:
				s.upsertAgent(resp.Agent)
			}
		})
	}()
}

// StartFreshWithHandoff drops the agent's provider session and seeds its next turn with the conversation's chat history, for a provider that cannot compact natively.
func (s *AppState) StartFreshWithHandoff(agentID string) {
	cl := s.Client()
	if cl == nil || agentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := cl.CompactAgent(ctx, protocol.AgentCompactRequest{AgentID: agentID, Handoff: true})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(resp.Agent)
		})
	}()
}

// SetAgentAutoCompact sets the agent's auto-compact override, or follows the daemon default again with nil.
func (s *AppState) SetAgentAutoCompact(agentID string, setting *protocol.AutoCompactSetting) {
	cl := s.Client()
	if cl == nil || agentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.SetAgentAutoCompact(ctx, protocol.AgentAutoCompactSetRequest{AgentID: agentID, Setting: setting})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(ag)
		})
	}()
}

// SetAutoCompactConfig saves the active daemon's auto-compact default through its config.
func (s *AppState) SetAutoCompactConfig(c protocol.AutoCompactConfig) {
	cl := s.Client()
	if cl == nil {
		return
	}
	cfg := s.DaemonConfig.GetUntracked()
	cfg.AutoCompact = c
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		saved, err := cl.SetDaemonConfig(ctx, cfg)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.DaemonConfig.Set(saved)
		})
	}()
}

// AutoCompactOf reports whether an agent compacts automatically and at which threshold, from its override and the daemon default. Reactive.
func (s *AppState) AutoCompactOf(ag *protocol.AgentSnapshot) (bool, int) {
	var override *protocol.AutoCompactSetting
	if ag != nil {
		override = ag.AutoCompact
	}
	return protocol.ResolveAutoCompact(s.DaemonConfig.Get().AutoCompact, override)
}
