package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetAgentUsageLimit arms (autoResume true) or cancels (false) the continuation of an agent stopped by its account usage limit, or continues it now. runID names the limited turn the banner showed, so a banner left over from an earlier limit does not act.
func (s *AppState) SetAgentUsageLimit(agentID, runID string, autoResume *bool, resumeNow bool) {
	cl := s.Client()
	if cl == nil || agentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.SetAgentUsageLimit(ctx, protocol.AgentUsageLimitSetRequest{AgentID: agentID, RunID: runID, AutoResume: autoResume, ResumeNow: resumeNow})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(ag)
		})
	}()
}
