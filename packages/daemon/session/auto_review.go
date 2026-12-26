//go:build !js

package session

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetAutoReviewer registers the model reviewer the auto permission mode hands requests to that its static policy cannot decide. Without one, those requests go to the user.
func (m *Manager) SetAutoReviewer(gen autoreview.Generator) {
	m.autoReviewer.Store(&gen)
}

func (m *Manager) autoReviewGenerator() autoreview.Generator {
	if p := m.autoReviewer.Load(); p != nil {
		return *p
	}
	return nil
}

// autoReviewPermission decides a permission request of a session in auto mode. done reports that the request was settled without the user and resp is the answer; otherwise review is the ask decision to attach to the pending permission. grant is the user's earlier "allow always": one for the tool still covers tools the classifier cannot vouch for, but never shell commands or file edits, whose risk depends on their input rather than the tool; one for this command covers it.
func (m *Manager) autoReviewPermission(ctx context.Context, la *liveSession, sink *managerSink, req protocol.SessionPermissionRequest, grant permissionGrant) (resp protocol.PermissionResponseRequest, review *protocol.AutoReview, done bool) {
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	rreq := autoreview.Request{
		Permission: req,
		Roots:      append([]string{snap.Cwd}, m.foldersOf(snap)...),
		Intent:     func() []string { return m.recentUserIntent(snap.ID) },
		Provider:   snap.Provider,
		Model:      snap.Model,
	}
	answer := func(d protocol.PermissionDecision) protocol.PermissionResponseRequest {
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: d}
	}
	action, verdict := autoreview.Classified(rreq)
	switch verdict.Outcome {
	case autoreview.Allow:
		return answer(protocol.PermissionAllowOnce), nil, true
	case autoreview.Ask:
		log.Printf("auto review: session %s %s needs the user: %s", snap.ID, action.Tool, verdict.Reason)
		return protocol.PermissionResponseRequest{}, &protocol.AutoReview{Decision: protocol.AutoReviewAsk, Source: protocol.AutoReviewSourcePolicy, ToolName: action.Tool, Target: action.Target(), Reason: verdict.Code}, false
	}
	if grant == commandGranted {
		return answer(protocol.PermissionAllowOnce), nil, true
	}
	if grant == toolGranted && action.Kind != autoreview.KindShell && action.Kind != autoreview.KindEdit {
		return answer(protocol.PermissionAllowAlways), nil, true
	}

	d := autoreview.Reviewed(ctx, m.autoReviewGenerator(), rreq, action, verdict)
	// Model reasons are free text that may quote user data, so only the decision and the host policy reason are logged.
	log.Printf("auto review: session %s %s -> %s (%s; %s)", snap.ID, action.Tool, d.Review.Decision, d.Review.Source, d.PolicyReason)
	switch d.Review.Decision {
	case protocol.AutoReviewAllow:
		sink.OnAutoReview(d.Review)
		return answer(protocol.PermissionAllowOnce), nil, true
	case protocol.AutoReviewBlock:
		sink.OnAutoReview(d.Review)
		r := answer(protocol.PermissionDeny)
		r.Message = "Kaji auto review blocked this action: " + d.Review.Reason + " Try a safer approach, or ask the user if the action is really needed."
		return r, nil, true
	}
	if d.Review.Source == protocol.AutoReviewSourceUnavailable && ctx.Err() == nil {
		m.noteAutoReviewUnavailable(la, sink)
	}
	return protocol.PermissionResponseRequest{}, &d.Review, false
}

// noteAutoReviewUnavailable records, once per session, that the reviewer could not run and requests now need the user's confirmation, so an outage never looks like a model verdict.
func (m *Manager) noteAutoReviewUnavailable(la *liveSession, sink *managerSink) {
	la.mu.Lock()
	first := !la.autoReviewNoticed
	la.autoReviewNoticed = true
	la.mu.Unlock()
	if first {
		sink.OnAutoReview(protocol.AutoReview{Decision: protocol.AutoReviewAsk, Source: protocol.AutoReviewSourceUnavailable, Notice: true})
	}
}

// recentUserIntent returns the text of the session's last user messages, oldest first: the authorization the reviewer judges actions against. Messages from other sessions are not user-authored and are left out.
func (m *Manager) recentUserIntent(sessionID string) []string {
	rows, err := m.store.ListTimelinePrompts(sessionID)
	if err != nil {
		return nil
	}
	var out []string
	for i := len(rows) - 1; i >= 0 && len(out) < 3; i-- {
		if text := strings.TrimSpace(rows[i].Item.Text); text != "" {
			out = append(out, text)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// OnAutoReview appends a collapsed auto review row to the running turn.
func (s *managerSink) OnAutoReview(review protocol.AutoReview) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.mgr.store.AppendTimelineRow(s.sessionID, s.epoch, protocol.TimelineItem{
		Type:       protocol.TimelineAutoReview,
		TurnID:     s.turnID,
		AutoReview: &review,
	})
	if err != nil {
		return
	}
	s.updateLastSeq(row.Sequence)
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &row,
		Timestamp: time.Now().UTC(),
	})
}
