package state

import (
	"maps"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A rendered decision is tied to the originating host and request, even when two daemons list the same session ID.
func matchesDecision(c SlotCard, sessions []protocol.SessionSnapshot) bool {
	for i := range sessions {
		a := &sessions[i]
		if a.Archived || a.ID != c.Session.ID || a.WorkspaceID != c.Session.WorkspaceID || a.Epoch != c.Session.Epoch {
			continue
		}
		if c.Kind == SlotPermission {
			return slices.ContainsFunc(a.PendingPermissions, func(p protocol.SessionPermissionRequest) bool {
				return p.ID == c.Permission.ID && p.CreatedAt.Equal(c.Permission.CreatedAt)
			})
		}
		if c.Kind == SlotQuestion {
			return slices.ContainsFunc(a.PendingQuestions, func(q protocol.SessionQuestionRequest) bool {
				return q.ID == c.Question.ID && q.CreatedAt.Equal(c.Question.CreatedAt)
			})
		}
	}
	return false
}

func (s *AppState) decisionTarget(c SlotCard) (RemoteHost, bool) {
	if c.Origin != "" && s.ActiveHostID.GetUntracked() != c.Origin {
		return RemoteHost{}, false
	}
	if c.HostID == "" {
		return RemoteHost{}, matchesDecision(c, s.Sessions.GetUntracked())
	}
	h, ok := s.RemoteSessions.GetUntracked()[c.HostID]
	return h, ok && h.Status != RemoteOffline && h.ServerID == c.ServerID && matchesDecision(c, h.Sessions)
}

// DecidePermission answers permission card c. An "always" covers the whole tool, whatever it runs (AlwaysAllowCard covers less).
func (s *AppState) DecidePermission(c SlotCard, dec protocol.PermissionDecision, message string) bool {
	return s.decidePermission(c, dec, "", message)
}

// AlwaysAllowCard allows permission card c for the rest of the session: what its command does when the request names that, else its tool.
func (s *AppState) AlwaysAllowCard(c SlotCard) bool {
	return s.decidePermission(c, protocol.PermissionAllowAlways, alwaysScope(protocol.PermissionAllowAlways, c.Permission), "")
}

// alwaysScope is the narrowest scope request p offers for decision dec.
func alwaysScope(dec protocol.PermissionDecision, p protocol.SessionPermissionRequest) string {
	if dec == protocol.PermissionAllowAlways && len(p.AlwaysRules) > 0 {
		return protocol.PermissionScopeCommand
	}
	return ""
}

func (s *AppState) decidePermission(c SlotCard, dec protocol.PermissionDecision, scope, message string) bool {
	h, ok := s.decisionTarget(c)
	if !ok || c.Kind != SlotPermission {
		return false
	}
	if c.HostID == "" {
		// A connection that was just lost keeps its client until the next dial.
		if s.Client() == nil || s.ConnStatus.GetUntracked() != "connected" {
			s.NotifyError(locales.DaemonNotConnected(s.Scope))
			return false
		}
		s.resolveLocalPermission(protocol.PermissionResponseRequest{SessionID: c.Session.ID, PermissionID: c.Permission.ID, Decision: dec, Scope: scope, Message: message})
		return true
	}
	req := protocol.PermissionResponseRequest{SessionID: c.Session.ID, PermissionID: c.Permission.ID, Decision: dec, Scope: scope, Message: message}
	s.routeToRemote(h, protocol.MsgPermissionRespReq, req, func(a *protocol.SessionSnapshot) {
		a.PendingPermissions = slices.DeleteFunc(slices.Clone(a.PendingPermissions), func(p protocol.SessionPermissionRequest) bool { return p.ID == c.Permission.ID })
	}, c.Session.ID, func() {
		if message != "" {
			s.keepUnsent(UnsentFromHome(c.Session.ID), Unsent{Text: message})
		}
	})
	return true
}

// DraftQuestion keeps remote form answers separate without changing the request ID on the wire.
func (c SlotCard) DraftQuestion() protocol.SessionQuestionRequest {
	q := c.Question
	if c.HostID != "" {
		q.ID = hostDraftKey(c.HostID, c.Session.ID+"/"+q.ID)
	}
	return q
}

func (s *AppState) answerCard(c SlotCard, approved bool) bool {
	h, ok := s.decisionTarget(c)
	if !ok || c.Kind != SlotQuestion {
		return false
	}
	q := c.DraftQuestion()
	if c.HostID == "" {
		if approved {
			s.SubmitQuestion(q)
		} else {
			s.DeclineQuestion(q)
		}
		return true
	}
	a := s.QuestionAnswerOf(q)
	req := protocol.QuestionAnswerRequest{SessionID: c.Session.ID, QuestionID: c.Question.ID, Approved: approved}
	if q.Kind == QuestionKindPlan {
		req.Feedback = strings.TrimSpace(a.Notes)
	} else {
		req.Answers = maps.Clone(a.Picked)
		if notes := strings.TrimSpace(a.Notes); notes != "" {
			if req.Answers == nil {
				req.Answers = make(map[string]string, 1)
			}
			req.Answers[protocol.QuestionNotes] = notes
		}
		req.Attachments = s.remoteQuestionAttachments(q.ID)
	}
	s.routeToRemote(h, protocol.MsgSessionQuestionAnswerReq, req, func(a *protocol.SessionSnapshot) {
		a.PendingQuestions = slices.DeleteFunc(slices.Clone(a.PendingQuestions), func(q protocol.SessionQuestionRequest) bool { return q.ID == req.QuestionID })
	}, c.Session.ID, s.takeQuestionDraft(q.ID))
	return true
}
