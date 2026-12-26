package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CompactionState is the client side of native context compaction: the session whose provider could not compact, for which the chat offers a fresh start with a chat-history handoff instead.
type CompactionState struct {
	// HandoffOffer is the session /compact found unable to compact natively; the offer is open while it is set.
	HandoffOffer *core.Signal[string]
}

func newCompactionState(cx *core.Scope) *CompactionState {
	return &CompactionState{HandoffOffer: core.NewSignal(cx, "")}
}

// CompactSession asks the daemon to compact the session's provider context with optional instructions; a busy session compacts once its turn ends. A provider that cannot compact natively opens the handoff offer instead.
func (s *AppState) CompactSession(sessionID, instructions string) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := cl.CompactSession(ctx, protocol.SessionCompactRequest{SessionID: sessionID, Instructions: instructions})
		s.Scope.Post(func() {
			switch {
			case err != nil:
				s.NotifyError(err.Error())
			case resp.Unsupported:
				s.Compaction.HandoffOffer.Set(sessionID)
			default:
				s.upsertSession(resp.Session)
			}
		})
	}()
}

// StartFreshWithHandoff drops the session's provider session and seeds its next turn with the conversation's chat history, for a provider that cannot compact natively.
func (s *AppState) StartFreshWithHandoff(sessionID string) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := cl.CompactSession(ctx, protocol.SessionCompactRequest{SessionID: sessionID, Handoff: true})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(resp.Session)
		})
	}()
}

// SetSessionAutoCompact sets the session's auto-compact override, or follows the daemon default again with nil.
func (s *AppState) SetSessionAutoCompact(sessionID string, setting *protocol.AutoCompactSetting) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.SetSessionAutoCompact(ctx, protocol.SessionAutoCompactSetRequest{SessionID: sessionID, Setting: setting})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}

// EditAutoCompact changes the active daemon's auto-compact default through its config; after, when not nil, runs once the daemon saved it.
func (s *AppState) EditAutoCompact(edit func(*protocol.AutoCompactConfig), after func(protocol.DaemonConfig)) {
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { edit(&cfg.AutoCompact) }, after)
}

// AutoCompactOf reports whether a session compacts automatically and at which threshold, from its override and the daemon default. Reactive.
func (s *AppState) AutoCompactOf(ag *protocol.SessionSnapshot) (bool, int) {
	var override *protocol.AutoCompactSetting
	if ag != nil {
		override = ag.AutoCompact
	}
	return protocol.ResolveAutoCompact(s.DaemonConfig.Get().AutoCompact, override)
}
