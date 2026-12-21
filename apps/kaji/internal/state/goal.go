package state

import (
	"context"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleGoalCommand runs the /goal composer command on the selected agent: an objective sets the goal, pause and resume control it, and clear (or stop, off, cancel, reset, none) removes it, following Cindy's /goal. A command with attachments is refused and its draft kept.
func (s *AppState) handleGoalCommand(text, args string) {
	agentID := s.SelectedAgentID.GetUntracked()
	switch {
	case agentID == "":
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.GoalNeedsAgent(s.Scope))
		return
	case len(s.PendingAttachments.GetUntracked()) > 0:
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.GoalNoAttachments(s.Scope))
		return
	case args == "":
		s.ComposerDraft.Set(text)
		s.NotifyInfo(locales.GoalCommandUsage(s.Scope))
		return
	}
	switch strings.ToLower(args) {
	case "pause":
		s.SetAgentGoalPaused(agentID, true)
	case "resume", "continue":
		s.SetAgentGoalPaused(agentID, false)
	case "clear", "stop", "off", "cancel", "reset", "none":
		s.ClearAgentGoal(agentID)
	default:
		s.agentGoalCall(func(ctx context.Context, cl *client.Client) (protocol.AgentSnapshot, error) {
			return cl.SetAgentGoal(ctx, protocol.AgentGoalSetRequest{AgentID: agentID, Objective: args})
		})
	}
}

// SetAgentGoalPaused pauses (true) or resumes (false) an agent's goal.
func (s *AppState) SetAgentGoalPaused(agentID string, paused bool) {
	s.agentGoalCall(func(ctx context.Context, cl *client.Client) (protocol.AgentSnapshot, error) {
		return cl.UpdateAgentGoal(ctx, protocol.AgentGoalUpdateRequest{AgentID: agentID, Paused: &paused})
	})
}

// ClearAgentGoal removes an agent's goal.
func (s *AppState) ClearAgentGoal(agentID string) {
	s.agentGoalCall(func(ctx context.Context, cl *client.Client) (protocol.AgentSnapshot, error) {
		return cl.ClearAgentGoal(ctx, agentID)
	})
}

// agentGoalCall runs one goal request off the UI thread and shows the agent it returns, or the error.
func (s *AppState) agentGoalCall(call func(ctx context.Context, cl *client.Client) (protocol.AgentSnapshot, error)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := call(ctx, cl)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(ag)
		})
	}()
}
