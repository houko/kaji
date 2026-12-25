package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetSessionLimits changes a session's own turn limits, cost cap or budget, or continues it once past the limit it stopped at; the daemon answers with the session after the change.
func (s *AppState) SetSessionLimits(req protocol.SessionLimitsSetRequest) {
	cl := s.Client()
	if cl == nil || req.SessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.SetSessionLimits(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}

// SetLimitSettings edits the daemon's turn limits, session cost cap and default child budget.
func (s *AppState) SetLimitSettings(edit func(cfg *protocol.DaemonConfig)) {
	if s.Client() == nil {
		return
	}
	s.UpdateDaemonConfig(edit, nil)
}
