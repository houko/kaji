package state

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// heartbeatInterval and activityHeartbeatThrottle follow Paseo's client-activity-tracker.
	heartbeatInterval         = 15 * time.Second
	activityHeartbeatThrottle = 5 * time.Second
)

// presenceTracker ports Paseo's client activity tracker: it remembers where the user looks and when they last acted, and builds the client_heartbeat the daemon routes notifications with.
type presenceTracker struct {
	mu                  sync.Mutex
	deviceType          string
	lastActivityAt      time.Time
	appVisible          bool
	visibilityChangedAt time.Time
	focusedSessionID    string
	focusedTerminalID   string
	// splitSessionID is the session the split pane shows beside the focused one.
	splitSessionID  string
	lastImmediateAt time.Time
	// kick asks the heartbeat loop for an immediate heartbeat. All heartbeats go out from that one loop so they reach the daemon in order and the latest presence wins.
	kick chan struct{}
}

func newPresenceTracker(deviceType string, visible bool, now time.Time) *presenceTracker {
	return &presenceTracker{deviceType: deviceType, lastActivityAt: now, appVisible: visible, visibilityChangedAt: now, kick: make(chan struct{}, 1)}
}

// recordActivity notes a user interaction and reports whether an immediate heartbeat is due (at most one per activityHeartbeatThrottle).
func (p *presenceTracker) recordActivity(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastActivityAt = now
	if now.Sub(p.lastImmediateAt) < activityHeartbeatThrottle {
		return false
	}
	p.lastImmediateAt = now
	return true
}

// recordInputAt notes the user's last input in any app, which the system's idle time gives; it only moves the last activity forward.
func (p *presenceTracker) recordInputAt(at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if at.After(p.lastActivityAt) {
		p.lastActivityAt = at
	}
}

// update applies the focused session/terminal and app visibility and reports whether anything changed. A focus change or the app coming back counts as user activity.
func (p *presenceTracker) update(sessionID, terminalID string, visible bool, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := false
	if p.focusedSessionID != sessionID || p.focusedTerminalID != terminalID {
		p.focusedSessionID, p.focusedTerminalID = sessionID, terminalID
		p.lastActivityAt = now
		changed = true
	}
	if p.appVisible != visible {
		p.appVisible = visible
		p.visibilityChangedAt = now
		if visible {
			p.lastActivityAt = now
		}
		changed = true
	}
	return changed
}

// setSplitSession applies the session the split pane shows and reports whether it changed, which counts as user activity as a focus change does.
func (p *presenceTracker) setSplitSession(sessionID string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.splitSessionID == sessionID {
		return false
	}
	p.splitSessionID = sessionID
	p.lastActivityAt = now
	return true
}

func (p *presenceTracker) heartbeat() protocol.ClientHeartbeat {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := p.visibilityChangedAt
	return protocol.ClientHeartbeat{
		DeviceType:             p.deviceType,
		FocusedSessionID:       p.focusedSessionID,
		SplitSessionID:         p.splitSessionID,
		FocusedTerminalID:      p.focusedTerminalID,
		LastActivityAt:         p.lastActivityAt.UTC(),
		AppVisible:             p.appVisible,
		AppVisibilityChangedAt: &changed,
	}
}

// attentionClearer ports Paseo's session attention controller: a session's unread finish or error clears when the user brings it on screen (or asks to), not merely because it finished while on screen.
type attentionClearer struct {
	focusedSessionID string
	pending          bool
	// inFlight are the sessions being marked as read.
	inFlight map[string]bool
}

// request asks to read the session on screen again, as Paseo's controller does when its input gains focus; observe performs it.
func (c *attentionClearer) request(focusedSessionID string) {
	if focusedSessionID != "" && focusedSessionID == c.focusedSessionID {
		c.pending = true
	}
}

// observe takes the session currently on screen ("" for none) and whether the client is ready to clear it; it returns the session to clear, or "".
func (c *attentionClearer) observe(focusedSessionID string, ready bool, session *protocol.SessionSnapshot) string {
	if focusedSessionID == "" {
		c.focusedSessionID, c.pending = "", false
		return ""
	}
	if focusedSessionID != c.focusedSessionID {
		c.focusedSessionID, c.pending = focusedSessionID, true
	}
	if !c.pending || !ready || session == nil {
		return ""
	}
	c.pending = false
	return c.start(session)
}

// start returns session as one being marked as read from now on, or "" when it has nothing to clear.
func (c *attentionClearer) start(session *protocol.SessionSnapshot) string {
	if !session.AttentionRequired || protocol.AttentionKind(session.AttentionReason) == protocol.AttentionPermission || c.inFlight[session.ID] {
		return ""
	}
	if c.inFlight == nil {
		c.inFlight = map[string]bool{}
	}
	c.inFlight[session.ID] = true
	return session.ID
}

// leave takes the session whose conversation the user just left on a phone and returns it when it has something to clear, or "". The conversation fills a phone's screen, so what arrived while it was open was seen, unlike at a desk the user may be away from.
func (c *attentionClearer) leave(session *protocol.SessionSnapshot) string {
	if session == nil {
		return ""
	}
	return c.start(session)
}

// initAttention binds notification preferences and starts presence reporting, attention clearing and the icon badge.
func (s *AppState) initAttention(cx *core.Scope) {
	s.NotificationPrefsPref = core.NewPersisted(cx, "kaji.notificationPreferences", "", core.PersistOptions{})
	s.NotificationSound = core.NewPersisted(cx, "kaji.notificationSound", true, core.PersistOptions{})
	deviceType := "desktop"
	switch cx.Env().Idiom() {
	case core.IdiomPhone, core.IdiomTablet:
		deviceType = "mobile"
	}
	s.presence = newPresenceTracker(deviceType, cx.Env().Lifecycle() != core.LifecycleBackground, time.Now())
	s.attnClear = &attentionClearer{}
	s.notifySound = &notificationSound{}
	s.QuestionDrafts = core.NewSignalFunc(cx, questionDraftMap{}, nil)
	s.QuestionAnswers = core.NewSignalFunc(cx, map[string]QuestionAnswer{}, nil)
	s.initNotificationRetirement(cx)
	s.initBadge(cx)

	focusedSession := func() string {
		if s.ActiveNav.Get() != NavWorkspace {
			return ""
		}
		if s.ActivePane.Get() == PaneChat || s.SplitPane.Get() == PaneChat {
			return s.SelectedSessionID.Get()
		}
		return ""
	}
	focusedTerminal := func() string {
		if s.ActiveNav.Get() != NavWorkspace {
			return ""
		}
		if s.ActivePane.Get() == PaneTerminal || s.SplitPane.Get() == PaneTerminal {
			return s.ActiveTerminalID.Get()
		}
		return ""
	}

	// Report focus and visibility changes at once.
	cx.Effect(func() {
		sessionID, terminalID, splitID := focusedSession(), focusedTerminal(), s.presenceSplitSession()
		visible := cx.Env().Lifecycle() != core.LifecycleBackground
		cx.Untrack(func() {
			now := time.Now()
			changed := s.presence.update(sessionID, terminalID, visible, now)
			if s.presence.setSplitSession(splitID, now) || changed {
				s.sendHeartbeat()
			}
		})
	})
	// Bringing a session on screen marks its finish or error as read; requested is true when the user works in the session's composer, which reads a finish that arrived while the session was already on screen (Paseo's clearOnInputFocus).
	acknowledgeFocusedSession := func(requested bool) {
		sessionID := focusedSession()
		visible := cx.Env().Lifecycle() != core.LifecycleBackground
		ready := s.ConnStatus.Get() == "connected"
		var session *protocol.SessionSnapshot
		if sessionID != "" {
			list := s.Sessions.Get()
			if idx := s.sessionIdx.findSession(list, sessionID); idx >= 0 {
				session = &list[idx]
			}
		}
		if !visible {
			sessionID = ""
		}
		cx.Untrack(func() {
			if requested {
				s.attnClear.request(sessionID)
			}
			if id := s.attnClear.observe(sessionID, ready, session); id != "" {
				s.clearSessionAttentionAsync(id)
			}
		})
	}
	cx.Effect(func() { acknowledgeFocusedSession(false) })
	if cx.Env().Idiom() == core.IdiomPhone {
		shown := ""
		cx.Effect(func() {
			sessionID := focusedSession()
			cx.Untrack(func() {
				left := shown
				shown = sessionID
				if left == "" || left == sessionID {
					return
				}
				if id := s.attnClear.leave(s.sessionUntracked(left)); id != "" {
					s.clearSessionAttentionAsync(id)
				}
			})
		})
	}
	// Typing a prompt is activity too, and reads the session on screen.
	cx.Effect(func() {
		_ = s.ComposerDraft.Get()
		cx.Untrack(func() {
			s.RecordUserActivity()
			acknowledgeFocusedSession(true)
		})
	})

	// The system's idle time counts input in other apps too, so a desktop user working in another app stays present (Paseo desktop's idle-time presence); each periodic heartbeat samples it for the next one.
	sampleIdleTime := func() {
		desktop.IdleTime(cx, func(idle time.Duration, available bool) {
			if available {
				s.presence.recordInputAt(time.Now().Add(-idle))
			}
		})
	}
	sampleIdleTime()

	stop := make(chan struct{})
	cx.Cleanup(func() { close(stop) })
	go func() {
		t := time.NewTicker(heartbeatInterval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				cx.Post(sampleIdleTime)
			case <-s.presence.kick:
			}
			s.writeHeartbeat()
		}
	}()
}

// RecordUserActivity notes that the user just interacted with the app, so notifications go to this device rather than to a phone, at once rather than at the next sample of the system's idle time.
func (s *AppState) RecordUserActivity() {
	if s.presence != nil && s.presence.recordActivity(time.Now()) {
		s.sendHeartbeat()
	}
}

// sendHeartbeat asks the heartbeat loop to report presence now, without blocking the caller.
func (s *AppState) sendHeartbeat() {
	if s.presence == nil {
		return
	}
	select {
	case s.presence.kick <- struct{}{}:
	default:
	}
}

// writeHeartbeat sends the current presence to the connected daemon; only the heartbeat loop calls it.
func (s *AppState) writeHeartbeat() {
	cl := s.Client()
	if cl == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = cl.SendClientHeartbeat(ctx, s.presence.heartbeat())
}

func (s *AppState) clearSessionAttentionAsync(sessionID string) {
	cl := s.Client()
	if cl == nil {
		delete(s.attnClear.inFlight, sessionID)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		sessions, err := cl.ClearSessionAttention(ctx, sessionID)
		s.Scope.Post(func() {
			delete(s.attnClear.inFlight, sessionID)
			if err != nil {
				if outboxRetryable(err) {
					// The connection was lost, so the session on screen is read once it is back.
					s.attnClear.request(sessionID)
				}
				return
			}
			for _, a := range sessions {
				s.upsertSession(a)
			}
		})
	}()
}

// WorkspaceStateBucket returns the workspace's most urgent session state (protocol.Bucket*), tracked.
func (s *AppState) WorkspaceStateBucket(workspaceID string) string {
	if s.wsSessionSummary != nil {
		if st, ok := s.wsSessionSummary.Get().byWS[workspaceID]; ok {
			return st.bucket
		}
		return protocol.BucketDone
	}
	return protocol.WorkspaceStateBucket(s.Sessions.Get(), workspaceID)
}

// WorkspaceAttentionKind is the workspace's attention kind (WorkspaceAttention), tracked.
func (s *AppState) WorkspaceAttentionKind(w protocol.Workspace) AttentionKind {
	if s.wsSessionSummary != nil {
		if w.Archived {
			return AttentionIdle
		}
		if w.IsSnoozed(time.Now()) {
			return AttentionSnoozed
		}
		if st, ok := s.wsSessionSummary.Get().byWS[w.ID]; ok {
			return st.kind
		}
		return AttentionIdle
	}
	kind, _, _ := WorkspaceAttention(w, s.Sessions.Get(), time.Now())
	return kind
}

// MarkWorkspaceRead clears the unread finishes and errors of every session in the workspace.
func (s *AppState) MarkWorkspaceRead(workspaceID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, err := cl.ClearWorkspaceAttention(ctx, workspaceID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// MarkWorkspaceUnread brings back the unread state of the workspace's latest settled session. The session on screen stays read until the user leaves it and returns, as Paseo ends the view before marking.
func (s *AppState) MarkWorkspaceUnread(workspaceID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, err := cl.MarkWorkspaceUnread(ctx, workspaceID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// NotificationPreferences returns this install's notification preferences (defaults filled in).
func (s *AppState) NotificationPreferences() protocol.NotificationPreferences {
	return protocol.ParseNotificationPreferences([]byte(s.NotificationPrefsPref.Get()))
}

// SetNotificationPreferences persists this install's notification preferences.
func (s *AppState) SetNotificationPreferences(p protocol.NotificationPreferences) {
	if b, err := json.Marshal(p); err == nil {
		_ = s.NotificationPrefsPref.Set(string(b))
	}
}

// handleSessionAttention shows the OS notification the daemon picked this client for, when the user's preferences take it.
func (s *AppState) handleSessionAttention(ev protocol.SessionAttentionEvent) {
	if !ev.ShouldNotify {
		return
	}
	if !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "session", Reason: ev.Reason, Muted: ev.Muted}) {
		return
	}
	cx := s.Scope
	var title string
	switch ev.Reason {
	case protocol.AttentionPermission:
		title = locales.NotifyTitleSessionPermission(cx)
	case protocol.AttentionError:
		title = locales.NotifyTitleSessionError(cx)
	default:
		title = locales.NotifyTitleSessionFinished(cx)
	}
	sessionTitle := ""
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID == ev.SessionID {
			sessionTitle = a.Title
			break
		}
	}
	if strings.TrimSpace(sessionTitle) != "" {
		title += " · " + sessionTitle
	}
	// A finish names where it happened, "<workspace> · <session>", and its body is the workspace status or the reply's first sentence the daemon chose.
	if ev.Reason == protocol.AttentionFinished {
		for _, w := range s.Workspaces.GetUntracked() {
			if w.ID == ev.WorkspaceID && strings.TrimSpace(w.Title) != "" {
				title = protocol.WorkspaceSessionTitle(w.Title, sessionTitle)
				break
			}
		}
	}
	n := core.Notification{
		ID:    protocol.SessionNotificationID(ev.SessionID),
		Title: title,
		Body:  ev.Notification.Body,
	}
	s.offerPermissionActions(ev, &n)
	s.offerReply(ev, &n)
	s.showNotification(n, nil)
}

// handleTerminalAttention shows a terminal's needs-input or finished notification when the daemon picked this client.
func (s *AppState) handleTerminalAttention(ev protocol.TerminalAttentionEvent) {
	if !ev.ShouldNotify {
		return
	}
	if !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "terminal", Reason: ev.Reason, Muted: ev.Muted}) {
		return
	}
	cx := s.Scope
	title := locales.NotifyTitleTerminalFinished(cx)
	if ev.Reason == protocol.TerminalAttentionNeedsInput {
		title = locales.NotifyTitleTerminalNeedsInput(cx)
	}
	s.showNotification(core.Notification{
		ID:    protocol.TerminalNotificationID(ev.WorkspaceID, ev.TerminalID),
		Title: title,
		Body:  ev.Body,
	}, nil)
}

// OpenNotificationTarget routes Studio notices, session IDs and terminal links to their destination, and runs opened once the session or the terminal shows, which may take until the host has listed it.
func (s *AppState) OpenNotificationTarget(id string, opened func()) {
	switch {
	case strings.HasPrefix(id, "studio:"):
		// A phone answers a mission on its orders page.
		s.Shell.OpenStudioOrders()
	case strings.HasPrefix(id, "session:"):
		s.openPressed(&pressedTarget{session: strings.TrimPrefix(id, "session:"), opened: opened})
	case strings.HasPrefix(id, "terminal:"):
		wsID, termID, ok := strings.Cut(strings.TrimPrefix(id, "terminal:"), ":")
		if !ok || termID == "" {
			return
		}
		if wsID == "" {
			for _, t := range s.Terminals.GetUntracked() {
				if t.ID == termID {
					wsID = t.WorkspaceID
					break
				}
			}
		}
		if wsID == "" {
			return
		}
		s.openPressed(&pressedTarget{workspace: wsID, terminal: termID, opened: opened})
	}
}

// OpenSession selects the session's workspace, the session and the chat pane.
func (s *AppState) OpenSession(sessionID string) bool {
	list := s.Sessions.GetUntracked()
	if idx := s.sessionIdx.findSession(list, sessionID); idx >= 0 {
		a := list[idx]
		s.SelectWorkspace(a.WorkspaceID)
		s.SelectSession(a.ID)
		s.ActivePane.Set(PaneChat)
		s.RecordUserActivity()
		return true
	}
	return false
}

// OpenAttention is where every "go handle it" entry lands (sidebar row, workspace.navigate.next_attention, Bots): the workspace's session that waits on the user, on its chat, with the attention slot asked to take focus. A workspace with nothing pending opens as SelectWorkspace restores it. It reports whether it landed on a session.
func (s *AppState) OpenAttention(wsID string) bool {
	if id := attentionSession(s.Sessions.GetUntracked(), wsID); id != "" && s.OpenSession(id) {
		s.Shell.FocusAttentionSlot.Set(true)
		return true
	}
	s.SelectWorkspace(wsID)
	return false
}

// attentionSession picks the session OpenAttention opens in workspace wsID, "" when none waits on the user: the top-level session through which the workspace's most urgent wait goes (WorkspaceAttention's ranking, the most recently active on a tie), whatever the workspace's snooze.
func attentionSession(sessions []protocol.SessionSnapshot, wsID string) string {
	kind, top, _, _ := sessionsAttention(sessions, wsID)
	if !kind.NeedsUser() {
		return ""
	}
	return top.ID
}

// NotificationLinkTarget turns a kaji://session/<id> or kaji://terminal/<workspace>/<id> link (paseo:// too) into an OpenNotificationTarget ID, or "".
func NotificationLinkTarget(link string) string {
	rest, ok := strings.CutPrefix(link, "kaji://")
	if !ok {
		rest, ok = strings.CutPrefix(link, "paseo://")
	}
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "session" && parts[1] != "":
		return "session:" + parts[1]
	case len(parts) == 3 && parts[0] == "terminal" && parts[2] != "":
		return "terminal:" + parts[1] + ":" + parts[2]
	}
	return ""
}
