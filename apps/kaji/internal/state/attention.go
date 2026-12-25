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
	focusedAgentID      string
	focusedTerminalID   string
	// splitAgentID is the agent the split pane shows beside the focused one.
	splitAgentID    string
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

// update applies the focused agent/terminal and app visibility and reports whether anything changed. A focus change or the app coming back counts as user activity.
func (p *presenceTracker) update(agentID, terminalID string, visible bool, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := false
	if p.focusedAgentID != agentID || p.focusedTerminalID != terminalID {
		p.focusedAgentID, p.focusedTerminalID = agentID, terminalID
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

// setSplitAgent applies the agent the split pane shows and reports whether it changed, which counts as user activity as a focus change does.
func (p *presenceTracker) setSplitAgent(agentID string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.splitAgentID == agentID {
		return false
	}
	p.splitAgentID = agentID
	p.lastActivityAt = now
	return true
}

func (p *presenceTracker) heartbeat() protocol.ClientHeartbeat {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := p.visibilityChangedAt
	return protocol.ClientHeartbeat{
		DeviceType:             p.deviceType,
		FocusedAgentID:         p.focusedAgentID,
		SplitAgentID:           p.splitAgentID,
		FocusedTerminalID:      p.focusedTerminalID,
		LastActivityAt:         p.lastActivityAt.UTC(),
		AppVisible:             p.appVisible,
		AppVisibilityChangedAt: &changed,
	}
}

// attentionClearer ports Paseo's agent attention controller: an agent's unread finish or error clears when the user brings it on screen (or asks to), not merely because it finished while on screen.
type attentionClearer struct {
	focusedAgentID string
	pending        bool
	inFlight       bool
}

// request asks to read the agent on screen again, as Paseo's controller does when its input gains focus; observe performs it.
func (c *attentionClearer) request(focusedAgentID string) {
	if focusedAgentID != "" && focusedAgentID == c.focusedAgentID {
		c.pending = true
	}
}

// observe takes the agent currently on screen ("" for none) and whether the client is ready to clear it; it returns the agent to clear, or "".
func (c *attentionClearer) observe(focusedAgentID string, ready bool, agent *protocol.AgentSnapshot) string {
	if focusedAgentID == "" {
		c.focusedAgentID, c.pending = "", false
		return ""
	}
	if focusedAgentID != c.focusedAgentID {
		c.focusedAgentID, c.pending = focusedAgentID, true
	}
	if !c.pending || !ready || agent == nil {
		return ""
	}
	c.pending = false
	if !agent.AttentionRequired || protocol.AttentionKind(agent.AttentionReason) == protocol.AttentionPermission || c.inFlight {
		return ""
	}
	c.inFlight = true
	return agent.ID
}

// leave takes the agent whose conversation the user just left on a phone and returns it when it has something to clear, or "". The conversation fills a phone's screen, so what arrived while it was open was seen, unlike at a desk the user may be away from.
func (c *attentionClearer) leave(agent *protocol.AgentSnapshot) string {
	if agent == nil || !agent.AttentionRequired || protocol.AttentionKind(agent.AttentionReason) == protocol.AttentionPermission || c.inFlight {
		return ""
	}
	c.inFlight = true
	return agent.ID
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

	focusedAgent := func() string {
		if s.ActiveNav.Get() != NavWorkspace {
			return ""
		}
		if s.ActivePane.Get() == PaneChat || s.SplitPane.Get() == PaneChat {
			return s.SelectedAgentID.Get()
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
		agentID, terminalID, splitID := focusedAgent(), focusedTerminal(), s.presenceSplitAgent()
		visible := cx.Env().Lifecycle() != core.LifecycleBackground
		cx.Untrack(func() {
			now := time.Now()
			changed := s.presence.update(agentID, terminalID, visible, now)
			if s.presence.setSplitAgent(splitID, now) || changed {
				s.sendHeartbeat()
			}
		})
	})
	// Bringing an agent on screen marks its finish or error as read; requested is true when the user works in the agent's composer, which reads a finish that arrived while the agent was already on screen (Paseo's clearOnInputFocus).
	acknowledgeFocusedAgent := func(requested bool) {
		agentID := focusedAgent()
		visible := cx.Env().Lifecycle() != core.LifecycleBackground
		ready := s.ConnStatus.Get() == "connected"
		var agent *protocol.AgentSnapshot
		if agentID != "" {
			list := s.Agents.Get()
			if idx := s.agentIdx.findAgent(list, agentID); idx >= 0 {
				agent = &list[idx]
			}
		}
		if !visible {
			agentID = ""
		}
		cx.Untrack(func() {
			if requested {
				s.attnClear.request(agentID)
			}
			if id := s.attnClear.observe(agentID, ready, agent); id != "" {
				s.clearAgentAttentionAsync(id)
			}
		})
	}
	cx.Effect(func() { acknowledgeFocusedAgent(false) })
	if cx.Env().Idiom() == core.IdiomPhone {
		shown := ""
		cx.Effect(func() {
			agentID := focusedAgent()
			cx.Untrack(func() {
				left := shown
				shown = agentID
				if left == "" || left == agentID {
					return
				}
				if id := s.attnClear.leave(s.agentUntracked(left)); id != "" {
					s.clearAgentAttentionAsync(id)
				}
			})
		})
	}
	// Typing a prompt is activity too, and reads the agent on screen.
	cx.Effect(func() {
		_ = s.ComposerDraft.Get()
		cx.Untrack(func() {
			s.RecordUserActivity()
			acknowledgeFocusedAgent(true)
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

func (s *AppState) clearAgentAttentionAsync(agentID string) {
	cl := s.Client()
	if cl == nil {
		s.attnClear.inFlight = false
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		agents, err := cl.ClearAgentAttention(ctx, agentID)
		s.Scope.Post(func() {
			s.attnClear.inFlight = false
			if err != nil {
				return
			}
			for _, a := range agents {
				s.upsertAgent(a)
			}
		})
	}()
}

// WorkspaceStateBucket returns the workspace's most urgent agent state (protocol.Bucket*), tracked.
func (s *AppState) WorkspaceStateBucket(workspaceID string) string {
	if s.wsAgentSummary != nil {
		if st, ok := s.wsAgentSummary.Get().byWS[workspaceID]; ok {
			return st.bucket
		}
		return protocol.BucketDone
	}
	return protocol.WorkspaceStateBucket(s.Agents.Get(), workspaceID)
}

// WorkspaceAttentionKind is the workspace's attention kind (WorkspaceAttention), tracked.
func (s *AppState) WorkspaceAttentionKind(w protocol.Workspace) AttentionKind {
	if s.wsAgentSummary != nil {
		if w.Archived {
			return AttentionIdle
		}
		if w.IsSnoozed(time.Now()) {
			return AttentionSnoozed
		}
		if st, ok := s.wsAgentSummary.Get().byWS[w.ID]; ok {
			return st.kind
		}
		return AttentionIdle
	}
	kind, _, _ := WorkspaceAttention(w, s.Agents.Get(), time.Now())
	return kind
}

// MarkWorkspaceRead clears the unread finishes and errors of every agent in the workspace.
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

// MarkWorkspaceUnread brings back the unread state of the workspace's latest settled agent. The agent on screen stays read until the user leaves it and returns, as Paseo ends the view before marking.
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

// handleAgentAttention shows the OS notification the daemon picked this client for, when the user's preferences take it.
func (s *AppState) handleAgentAttention(ev protocol.AgentAttentionEvent) {
	if !ev.ShouldNotify {
		return
	}
	if !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "agent", Reason: ev.Reason, Muted: ev.Muted}) {
		return
	}
	cx := s.Scope
	var title string
	switch ev.Reason {
	case protocol.AttentionPermission:
		title = locales.NotifyTitleAgentPermission(cx)
	case protocol.AttentionError:
		title = locales.NotifyTitleAgentError(cx)
	default:
		title = locales.NotifyTitleAgentFinished(cx)
	}
	agentTitle := ""
	for _, a := range s.Agents.GetUntracked() {
		if a.ID == ev.AgentID {
			agentTitle = a.Title
			break
		}
	}
	if strings.TrimSpace(agentTitle) != "" {
		title += " · " + agentTitle
	}
	// A finish names where it happened, "<workspace> · <agent>", and its body is the workspace status or the reply's first sentence the daemon chose.
	if ev.Reason == protocol.AttentionFinished {
		for _, w := range s.Workspaces.GetUntracked() {
			if w.ID == ev.WorkspaceID && strings.TrimSpace(w.Title) != "" {
				title = protocol.WorkspaceAgentTitle(w.Title, agentTitle)
				break
			}
		}
	}
	n := core.Notification{
		ID:    protocol.AgentNotificationID(ev.AgentID),
		Title: title,
		Body:  ev.Notification.Body,
	}
	s.offerPermissionActions(ev, &n)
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

// OpenNotificationTarget routes Studio notices, agent IDs and terminal links to their destination.
func (s *AppState) OpenNotificationTarget(id string) bool {
	switch {
	case strings.HasPrefix(id, "studio:"):
		// A phone answers a mission on its orders page.
		s.Shell.OpenStudioOrders()
		return true
	case strings.HasPrefix(id, "agent:"):
		return s.OpenAgent(strings.TrimPrefix(id, "agent:"))
	case strings.HasPrefix(id, "terminal:"):
		wsID, termID, ok := strings.Cut(strings.TrimPrefix(id, "terminal:"), ":")
		if !ok || termID == "" {
			return false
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
			return false
		}
		s.SelectWorkspace(wsID)
		s.ActivePane.Set(PaneTerminal)
		s.ActiveTerminalID.Set(termID)
		s.RecordUserActivity()
		return true
	}
	return false
}

// OpenAgent selects the agent's workspace, the agent and the chat pane.
func (s *AppState) OpenAgent(agentID string) bool {
	list := s.Agents.GetUntracked()
	if idx := s.agentIdx.findAgent(list, agentID); idx >= 0 {
		a := list[idx]
		s.SelectWorkspace(a.WorkspaceID)
		s.SelectAgent(a.ID)
		s.ActivePane.Set(PaneChat)
		s.RecordUserActivity()
		return true
	}
	return false
}

// OpenAttention is where every "go handle it" entry lands (sidebar row, workspace.navigate.next_attention, Bots): the workspace's agent that waits on the user, on its chat, with the attention slot asked to take focus. A workspace with nothing pending opens as SelectWorkspace restores it. It reports whether it landed on an agent.
func (s *AppState) OpenAttention(wsID string) bool {
	if id := attentionAgent(s.Agents.GetUntracked(), wsID); id != "" && s.OpenAgent(id) {
		s.Shell.FocusAttentionSlot.Set(true)
		return true
	}
	s.SelectWorkspace(wsID)
	return false
}

// attentionAgent picks the agent OpenAttention opens in workspace wsID, "" when none waits on the user: the top-level agent through which the workspace's most urgent wait goes (WorkspaceAttention's ranking, the most recently active on a tie), whatever the workspace's snooze.
func attentionAgent(agents []protocol.AgentSnapshot, wsID string) string {
	kind, top, _, _ := agentsAttention(agents, wsID)
	if !kind.NeedsUser() {
		return ""
	}
	return top.ID
}

// NotificationLinkTarget turns a kaji://agent/<id> or kaji://terminal/<workspace>/<id> link (paseo:// too) into an OpenNotificationTarget ID, or "".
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
	case len(parts) == 2 && parts[0] == "agent" && parts[1] != "":
		return "agent:" + parts[1]
	case len(parts) == 3 && parts[0] == "terminal" && parts[2] != "":
		return "terminal:" + parts[1] + ":" + parts[2]
	}
	return ""
}
