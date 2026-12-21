package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetAgentLimits changes an agent's own turn limits, cost cap or budget, or continues it once past the limit it stopped at; the daemon answers with the agent after the change.
func (s *AppState) SetAgentLimits(req protocol.AgentLimitsSetRequest) {
	cl := s.Client()
	if cl == nil || req.AgentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.SetAgentLimits(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(ag)
		})
	}()
}

// SetLimitSettings edits the daemon's turn limits, agent cost cap and default child budget.
func (s *AppState) SetLimitSettings(edit func(cfg *protocol.DaemonConfig)) {
	if s.Client() == nil {
		return
	}
	s.UpdateDaemonConfig(edit, nil)
}
