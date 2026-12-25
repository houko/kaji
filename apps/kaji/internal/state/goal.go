package state

import (
	"context"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleGoalCommand runs the /goal composer command on the selected session: an objective sets the goal, pause and resume control it, and clear (or stop, off, cancel, reset, none) removes it, following Cindy's /goal. A command with attachments is refused and its draft kept.
func (s *AppState) handleGoalCommand(text, args string) {
	sessionID := s.SelectedSessionID.GetUntracked()
	switch {
	case sessionID == "":
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.GoalNeedsSession(s.Scope))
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
		s.SetSessionGoalPaused(sessionID, true)
	case "resume", "continue":
		s.SetSessionGoalPaused(sessionID, false)
	case "clear", "stop", "off", "cancel", "reset", "none":
		s.ClearSessionGoal(sessionID)
	default:
		s.sessionGoalCall(func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error) {
			return cl.SetSessionGoal(ctx, protocol.SessionGoalSetRequest{SessionID: sessionID, Objective: args})
		})
	}
}

// SetSessionGoalPaused pauses (true) or resumes (false) a session's goal.
func (s *AppState) SetSessionGoalPaused(sessionID string, paused bool) {
	s.sessionGoalCall(func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error) {
		return cl.UpdateSessionGoal(ctx, protocol.SessionGoalUpdateRequest{SessionID: sessionID, Paused: &paused})
	})
}

// ClearSessionGoal removes a session's goal.
func (s *AppState) ClearSessionGoal(sessionID string) {
	s.sessionGoalCall(func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error) {
		return cl.ClearSessionGoal(ctx, sessionID)
	})
}

// sessionGoalCall runs one goal request off the UI thread and shows the session it returns, or the error.
func (s *AppState) sessionGoalCall(call func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error)) {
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
			s.upsertSession(ag)
		})
	}()
}
