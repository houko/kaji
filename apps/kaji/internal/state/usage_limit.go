package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetSessionUsageLimit arms (autoResume true) or cancels (false) the continuation of a session stopped by its account usage limit, or continues it now. runID names the limited turn the banner showed, so a banner left over from an earlier limit does not act.
func (s *AppState) SetSessionUsageLimit(sessionID, runID string, autoResume *bool, resumeNow bool) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.SetSessionUsageLimit(ctx, protocol.SessionUsageLimitSetRequest{SessionID: sessionID, RunID: runID, AutoResume: autoResume, ResumeNow: resumeNow})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}
