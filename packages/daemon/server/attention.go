//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// presenceThreshold is how long after its last reported activity a client still counts as present (Paseo's PRESENCE_THRESHOLD_MS).
const presenceThreshold = 180 * time.Second

// clientPresence is what the notification plan knows about one connected client.
type clientPresence struct {
	appVisible        bool
	lastActivityAt    time.Time // zero when the client never reported activity
	focusedSessionID  string
	splitSessionID    string
	focusedTerminalID string
}

func presenceFromHeartbeat(hb *protocol.ClientHeartbeat) clientPresence {
	if hb == nil {
		return clientPresence{}
	}
	return clientPresence{
		appVisible:        hb.AppVisible,
		lastActivityAt:    hb.LastActivityAt,
		focusedSessionID:  hb.FocusedSessionID,
		splitSessionID:    hb.SplitSessionID,
		focusedTerminalID: hb.FocusedTerminalID,
	}
}

// attentionTarget is what an attention event is about: a session or a terminal.
type attentionTarget struct {
	kind string // "session" | "terminal"
	id   string
}

func (p clientPresence) focusedOn(t *attentionTarget) bool {
	if t == nil {
		return false
	}
	if t.kind == "session" {
		return p.focusedSessionID == t.id || (p.splitSessionID != "" && p.splitSessionID == t.id)
	}
	return p.focusedTerminalID == t.id
}

// notificationPlan says which client shows the notification in-app (-1 for none) and whether a push goes out.
type notificationPlan struct {
	inAppRecipient int
	shouldPush     bool
}

// computeNotificationPlan ports Paseo's session-attention-policy: a present client (active within presenceThreshold) that has the app visible and is focused on the target suppresses the notification entirely; otherwise the most recently active present client gets it in-app, and a push goes out only when no client is present.
func computeNotificationPlan(states []clientPresence, target *attentionTarget, pushEligible bool, now time.Time) notificationPlan {
	recent := -1
	var recentAt time.Time
	for i, s := range states {
		if s.lastActivityAt.IsZero() {
			continue
		}
		at := s.lastActivityAt
		if at.After(now) {
			at = now
		}
		if now.Sub(at) > presenceThreshold {
			continue
		}
		if s.appVisible && s.focusedOn(target) {
			return notificationPlan{inAppRecipient: -1}
		}
		if recent < 0 || at.After(recentAt) {
			recent, recentAt = i, at
		}
	}
	if recent >= 0 {
		return notificationPlan{inAppRecipient: recent}
	}
	return notificationPlan{inAppRecipient: -1, shouldPush: pushEligible}
}

// mostRecentlyActive returns the index of the client that reported activity last, however long ago, or -1 when none ever did.
func mostRecentlyActive(states []clientPresence) int {
	best := -1
	for i, s := range states {
		if s.lastActivityAt.IsZero() {
			continue
		}
		if best < 0 || s.lastActivityAt.After(states[best].lastActivityAt) {
			best = i
		}
	}
	return best
}

// withInAppFallback hands a push that would reach no device to the most recently active client instead. Paseo leaves the notification to push when nobody is present, but many setups register no push device at all, and a desktop whose system gives no idle time (Wayland compositors other than GNOME and KDE, the web) looks absent while its user works in another app. Without this they would never hear about the session.
func withInAppFallback(plan notificationPlan, states []clientPresence, hasPushTarget func() bool) notificationPlan {
	if !plan.shouldPush || hasPushTarget() {
		return plan
	}
	if i := mostRecentlyActive(states); i >= 0 {
		return notificationPlan{inAppRecipient: i}
	}
	return plan
}

// attentionRouter holds the daemon's notification bookkeeping: which unread finish was already announced, each terminal's session activity, and which notifications went out as pushes (target to notification ID) so they can be retired.
type attentionRouter struct {
	mu                   sync.Mutex
	notifiedUnreadFinish map[string]time.Time
	terminals            map[string]terminalActivity
	pushed               map[string]string
}

// oncePerUnreadFinish lets a session's unread finish notify once. A session can finish many times while its first finish is unread (each reaction to background output, for instance); a finish nobody was told about, because the user had the session on screen, does not count.
func (r *attentionRouter) oncePerUnreadFinish(sessionID, reason string, unreadSince *time.Time, plan notificationPlan) notificationPlan {
	if reason != protocol.AttentionFinished || unreadSince == nil {
		return plan
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.notifiedUnreadFinish == nil {
		r.notifiedUnreadFinish = make(map[string]time.Time)
	}
	if last, ok := r.notifiedUnreadFinish[sessionID]; ok && last.Equal(*unreadSince) {
		return notificationPlan{inAppRecipient: -1}
	}
	if plan.shouldPush || plan.inAppRecipient >= 0 {
		r.notifiedUnreadFinish[sessionID] = *unreadSince
	}
	return plan
}

func (r *attentionRouter) forgetSession(sessionID string) {
	r.mu.Lock()
	delete(r.notifiedUnreadFinish, sessionID)
	r.mu.Unlock()
}

// --- Terminal session activity (ported from Paseo's TerminalActivityTracker) ---

type terminalActivity struct {
	state  string // "" (unknown) | "working" | "idle"
	reason string // "" | protocol.TerminalAttentionNeedsInput | protocol.TerminalAttentionFinished
}

// hookEventStates maps provider hook events to activity, as Paseo's session-hooks providers do.
var hookEventStates = map[string]map[string]string{
	"claude": {
		"UserPromptSubmit": "running",
		"Stop":             "idle",
		"StopFailure":      "idle",
		"SessionEnd":       "idle",
	},
	"codex": {
		"UserPromptSubmit":  "running",
		"PreToolUse":        "running",
		"PostToolUse":       "running",
		"PermissionRequest": "needs-input",
		"Stop":              "idle",
	},
	"opencode": {
		"session.status.busy":  "running",
		"session.status.retry": "running",
		"session.status.idle":  "idle",
		"permission.asked":     "needs-input",
		"permission.replied":   "running",
	},
}

// resolveHookActivity returns "running", "idle" or "needs-input" for a hook report, "" when it says nothing about activity. A report that already carries one of those states wins over the event table.
func resolveHookActivity(provider, event, state string) string {
	switch state {
	case "running", "idle", "needs-input":
		return state
	}
	return hookEventStates[strings.ToLower(provider)][event]
}

// applyTerminalActivity advances a terminal's activity and returns the attention reason the change raises ("" for none).
func (r *attentionRouter) applyTerminalActivity(terminalID, activity string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.terminals == nil {
		r.terminals = make(map[string]terminalActivity)
	}
	prev := r.terminals[terminalID]
	next := prev
	switch activity {
	case "running":
		next = terminalActivity{state: "working"}
	case "needs-input":
		next = terminalActivity{state: "idle", reason: protocol.TerminalAttentionNeedsInput}
	case "idle":
		switch {
		case prev.state == "working":
			next = terminalActivity{state: "idle", reason: protocol.TerminalAttentionFinished}
		case prev.reason == protocol.TerminalAttentionFinished:
			return ""
		default:
			next = terminalActivity{state: "idle"}
		}
	default:
		return ""
	}
	if next == prev {
		return ""
	}
	r.terminals[terminalID] = next
	return next.reason
}

// clearTerminalAttention marks a terminal's attention as seen; it reports whether there was any.
func (r *attentionRouter) clearTerminalAttention(terminalID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.terminals[terminalID]
	if !ok || cur.reason == "" {
		return false
	}
	r.terminals[terminalID] = terminalActivity{state: "idle"}
	return true
}

// --- Session RPCs ---

// handleAttentionSessionRPC handles client heartbeats and the attention/unread/snooze RPCs. It returns false for other message types.
func (d *Daemon) handleAttentionSessionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgClientHeartbeat:
		var hb protocol.ClientHeartbeat
		if err := json.Unmarshal(sm.Data, &hb); err != nil {
			return true
		}
		hb.FocusedSessionID = strings.TrimSpace(hb.FocusedSessionID)
		hb.SplitSessionID = strings.TrimSpace(hb.SplitSessionID)
		hb.FocusedTerminalID = strings.TrimSpace(hb.FocusedTerminalID)
		client.mu.Lock()
		client.presence = &hb
		client.mu.Unlock()
		if hb.AppVisible && hb.FocusedTerminalID != "" && d.attn.clearTerminalAttention(hb.FocusedTerminalID) {
			d.retireTerminalPush(hb.FocusedTerminalID)
		}
		return true

	case protocol.MsgClearSessionAttentionReq:
		var req protocol.ClearSessionAttentionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.replyIfRequested(client, protocol.MsgClearSessionAttentionResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.clearSessionAttention(req.SessionID)
		res.SessionID = req.SessionID
		d.replyIfRequested(client, protocol.MsgClearSessionAttentionResp, sm.RequestID, res, err)
		return true

	case protocol.MsgWorkspaceClearAttentionReq:
		var req protocol.WorkspaceClearAttentionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceClearAttentionResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.clearWorkspaceAttention(req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceClearAttentionResp, sm.RequestID, res, err)
		return true

	case protocol.MsgWorkspaceSnoozeReq:
		var req protocol.WorkspaceSnoozeRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceSnoozeResp, sm.RequestID, nil, err)
			return true
		}
		ws, err := d.setWorkspaceSnooze(req)
		d.sendSessionReply(client, protocol.MsgWorkspaceSnoozeResp, sm.RequestID, ws, err)
		return true

	case protocol.MsgWorkspaceMarkUnreadReq:
		var req protocol.WorkspaceMarkUnreadRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceMarkUnreadResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.markWorkspaceUnread(req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceMarkUnreadResp, sm.RequestID, res, err)
		return true
	}
	return false
}

// replyIfRequested answers only correlated requests, as clear_session_attention may be sent fire-and-forget.
func (d *Daemon) replyIfRequested(client *wsClient, respType, reqID string, data any, err error) {
	if reqID == "" {
		return
	}
	d.sendSessionReply(client, respType, reqID, data, err)
}

func (d *Daemon) clearSessionAttention(ids []string) (protocol.ClearSessionAttentionResponse, error) {
	if len(ids) == 0 {
		return protocol.ClearSessionAttentionResponse{}, errors.New("sessionId is required")
	}
	for _, id := range ids {
		if _, ok := d.sessions.Get(id); !ok {
			return protocol.ClearSessionAttentionResponse{}, fmt.Errorf("session not found: %s", id)
		}
	}
	out := protocol.ClearSessionAttentionResponse{Sessions: make([]protocol.SessionSnapshot, 0, len(ids))}
	for _, id := range ids {
		snap, err := d.sessions.ClearAttention(id)
		if err != nil {
			return out, err
		}
		out.Sessions = append(out.Sessions, snap)
	}
	return out, nil
}

func (d *Daemon) requireActiveWorkspace(workspaceID string) (protocol.Workspace, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return protocol.Workspace{}, errors.New("workspaceId is required")
	}
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok || ws.Archived {
		return protocol.Workspace{}, fmt.Errorf("workspace not found: %s", workspaceID)
	}
	return ws, nil
}

func (d *Daemon) clearWorkspaceAttention(workspaceID string) (protocol.WorkspaceClearAttentionResponse, error) {
	ws, err := d.requireActiveWorkspace(workspaceID)
	if err != nil {
		return protocol.WorkspaceClearAttentionResponse{WorkspaceID: workspaceID}, err
	}
	cleared := d.sessions.ClearWorkspaceAttention(ws.ID)
	if cleared == nil {
		cleared = []string{}
	}
	for _, t := range d.terminals.List(ws.ID) {
		if d.attn.clearTerminalAttention(t.ID) {
			d.retireTerminalPush(t.ID)
		}
	}
	return protocol.WorkspaceClearAttentionResponse{WorkspaceID: ws.ID, ClearedSessionIDs: cleared}, nil
}

func (d *Daemon) markWorkspaceUnread(workspaceID string) (protocol.WorkspaceMarkUnreadResponse, error) {
	ws, err := d.requireActiveWorkspace(workspaceID)
	if err != nil {
		return protocol.WorkspaceMarkUnreadResponse{WorkspaceID: workspaceID}, err
	}
	id, err := d.sessions.MarkWorkspaceUnread(ws.ID)
	if err != nil {
		return protocol.WorkspaceMarkUnreadResponse{WorkspaceID: ws.ID}, err
	}
	return protocol.WorkspaceMarkUnreadResponse{WorkspaceID: ws.ID, MarkedSessionID: id}, nil
}

// --- Attention fan-out ---

// goAttention runs fn on its own goroutine unless the daemon is closing; Close waits for every fn it started before closing the store.
func (d *Daemon) goAttention(fn func()) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.attnDispatch.Add(1)
	d.mu.Unlock()
	go func() {
		defer d.attnDispatch.Done()
		fn()
	}()
}

type presentClient struct {
	client   *wsClient
	presence clientPresence
}

// attentionAudience lists the authenticated clients allowed to receive eventType, with their latest presence.
func (d *Daemon) attentionAudience(eventType string) []presentClient {
	d.mu.RLock()
	list := make([]*wsClient, 0, len(d.clients))
	for _, c := range d.clients {
		list = append(list, c)
	}
	d.mu.RUnlock()
	out := make([]presentClient, 0, len(list))
	for _, c := range list {
		c.mu.Lock()
		ok := c.authenticated && !c.closed && c.perms.allowsOutbound(eventType)
		p := presenceFromHeartbeat(c.presence)
		c.mu.Unlock()
		if ok {
			out = append(out, presentClient{client: c, presence: p})
		}
	}
	return out
}

func audienceStates(aud []presentClient) []clientPresence {
	states := make([]clientPresence, len(aud))
	for i, a := range aud {
		states[i] = a.presence
	}
	return states
}

// dispatchSessionAttention routes a session attention signal: every client hears session_attention_required, the one client the plan picks is told to notify, and a push goes to devices whose preferences accept it when nobody is present.
func (d *Daemon) dispatchSessionAttention(sig session.AttentionSignal) {
	aud := d.attentionAudience(protocol.MsgSessionAttentionEvent)
	states := audienceStates(aud)
	muted := d.sessionAttentionMuted(sig.Session)
	kind := protocol.NotificationKind{Kind: "session", Reason: sig.Reason, Muted: muted}
	plan := computeNotificationPlan(states, &attentionTarget{kind: "session", id: sig.Session.ID}, true, time.Now())
	plan = withInAppFallback(plan, states, func() bool { return d.hub.HasAttentionPushTarget(kind) })
	if wakesSnooze(sig.Reason) {
		d.wakeWorkspace(sig.Session.WorkspaceID)
	} else if d.workspaceSnoozed(sig.Session.WorkspaceID) {
		// A snoozed workspace finishes quietly: no push and no in-app notification; it shows the unread finish when it wakes.
		plan = notificationPlan{inAppRecipient: -1}
	}
	if muted && !kind.NotificationUrgent() {
		// A muted workspace or session stays listed and keeps its unread badge, but finishes and fails silently. Its prompts still go out marked muted, and each device's MutedAllowUrgent decides (the push devices' preferences here, the app's in handleSessionAttention).
		plan = notificationPlan{inAppRecipient: -1}
	}
	plan = d.attn.oncePerUnreadFinish(sig.Session.ID, sig.Reason, sig.UnreadSince, plan)

	var assistant string
	if sig.Reason == protocol.AttentionFinished && sig.Message == "" {
		assistant, _ = d.sessions.LastAssistantMessage(sig.Session.ID)
	}
	n := protocol.BuildSessionAttentionNotification(d.cfgMgr.ServerID(), sig.Session, sig.Reason, assistant)
	if sig.Reason == protocol.AttentionFinished {
		d.finishedNotificationText(&n, sig.Session, assistant)
	}
	if preview := protocol.NotificationPreview(sig.Message); preview != "" {
		n.Body = preview
	}
	n = withNotificationAction(n, sig.Session, sig.Reason)
	n = d.redactNotification(sig.Session.WorkspaceID, n)

	if plan.shouldPush {
		d.attn.notePushed("session:"+sig.Session.ID, protocol.SessionNotificationID(sig.Session.ID))
		d.goAttention(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = d.hub.SendAttentionPush(ctx, n, kind)
		})
	}

	now := time.Now().UTC()
	for i, a := range aud {
		d.sendSessionReply(a.client, protocol.MsgSessionAttentionEvent, "", protocol.SessionAttentionEvent{
			SessionID:    sig.Session.ID,
			WorkspaceID:  sig.Session.WorkspaceID,
			Reason:       sig.Reason,
			Timestamp:    now,
			ShouldNotify: plan.inAppRecipient == i,
			Notification: n,
			Muted:        muted,
		}, nil)
	}
}

// handleTerminalHookActivity turns an agent CLI's hook report into terminal attention when its activity changes to needs-input or finished.
func (d *Daemon) handleTerminalHookActivity(terminalID, provider, event, state string) {
	if terminalID == "" {
		return
	}
	activity := resolveHookActivity(provider, event, state)
	if activity == "" {
		return
	}
	reason := d.attn.applyTerminalActivity(terminalID, activity)
	if reason == "" {
		return
	}
	var info protocol.TerminalInfo
	found := false
	for _, t := range d.terminals.List("") {
		if t.ID == terminalID {
			info, found = t, true
			break
		}
	}
	if !found {
		return
	}
	d.dispatchTerminalAttention(info, reason)
}

func (d *Daemon) dispatchTerminalAttention(info protocol.TerminalInfo, reason string) {
	aud := d.attentionAudience(protocol.MsgTerminalAttentionEvent)
	states := audienceStates(aud)
	muted := d.workspaceMuted(info.WorkspaceID)
	kind := protocol.NotificationKind{Kind: "terminal", Reason: reason, Muted: muted}
	plan := computeNotificationPlan(states, &attentionTarget{kind: "terminal", id: info.ID}, true, time.Now())
	plan = withInAppFallback(plan, states, func() bool { return d.hub.HasAttentionPushTarget(kind) })
	if reason == protocol.TerminalAttentionNeedsInput {
		d.wakeWorkspace(info.WorkspaceID)
	} else if d.workspaceSnoozed(info.WorkspaceID) {
		plan = notificationPlan{inAppRecipient: -1}
	}
	if muted && !kind.NotificationUrgent() {
		plan = notificationPlan{inAppRecipient: -1}
	}
	redacted := d.redactNotification(info.WorkspaceID, protocol.AttentionNotification{Title: protocol.TerminalAttentionTitle(reason), Body: info.Title})
	title, body := redacted.Title, redacted.Body
	if plan.shouldPush {
		notificationID := protocol.TerminalNotificationID(info.WorkspaceID, info.ID)
		data := map[string]any{"serverId": d.cfgMgr.ServerID(), "terminalId": info.ID, "cwd": info.Cwd, "notificationId": notificationID}
		if info.WorkspaceID != "" {
			data["workspaceId"] = info.WorkspaceID
		}
		d.attn.notePushed("terminal:"+info.ID, notificationID)
		d.goAttention(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = d.hub.SendAttentionPush(ctx, protocol.AttentionNotification{Title: title, Body: body, Data: data}, kind)
		})
	}
	for i, a := range aud {
		d.sendSessionReply(a.client, protocol.MsgTerminalAttentionEvent, "", protocol.TerminalAttentionEvent{
			ServerID:     d.cfgMgr.ServerID(),
			TerminalID:   info.ID,
			WorkspaceID:  info.WorkspaceID,
			Cwd:          info.Cwd,
			Reason:       reason,
			Title:        title,
			Body:         body,
			ShouldNotify: plan.inAppRecipient == i,
			Muted:        muted,
		}, nil)
	}
}
