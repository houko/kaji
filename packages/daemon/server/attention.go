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

	"github.com/coder/websocket"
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

// computeNotificationPlan ports Paseo's agent-attention-policy: a present client (active within presenceThreshold) that has the app visible and is focused on the target suppresses the notification entirely; otherwise the most recently active present client gets it in-app, and a push goes out only when no client is present.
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

// hookEventStates maps provider hook events to activity, as Paseo's agent-hooks providers do.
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

// unmarshalClientHeartbeatFallback keeps json.Unmarshal off handleAttentionSessionRPC's
// stack frame so the fast-path ClientHeartbeat never escapes to the heap.
func unmarshalClientHeartbeatFallback(data []byte) (protocol.ClientHeartbeat, error) {
	var hb protocol.ClientHeartbeat
	if err := json.Unmarshal(data, &hb); err != nil {
		return hb, err
	}
	hb.FocusedSessionID = strings.TrimSpace(hb.FocusedSessionID)
	hb.SplitSessionID = strings.TrimSpace(hb.SplitSessionID)
	hb.FocusedTerminalID = strings.TrimSpace(hb.FocusedTerminalID)
	return hb, nil
}

// handleAttentionSessionRPC handles client heartbeats and the attention/unread/snooze RPCs. It returns false for other message types.
func (d *Daemon) handleAttentionSessionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgClientHeartbeat:
		var hb protocol.ClientHeartbeat
		if !decodeClientHeartbeatFast(sm.Data, &hb) {
			var err error
			if hb, err = unmarshalClientHeartbeatFallback(sm.Data); err != nil {
				return true
			}
		}
		var prevBuf protocol.ClientHeartbeat
		var prev *protocol.ClientHeartbeat
		client.mu.Lock()
		if client.presence == nil {
			cp := hb
			client.presence = &cp
		} else {
			prevBuf = *client.presence
			prev = &prevBuf
			*client.presence = hb
		}
		client.mu.Unlock()
		d.writeRecaps(prev, &hb)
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

var attentionAudiencePool = sync.Pool{
	New: func() any {
		s := make([]presentClient, 0, 32)
		return &s
	},
}

// fillAttentionAudience populates dst with the authenticated clients allowed to receive eventType, with their latest presence.
func (d *Daemon) fillAttentionAudience(eventType string, dst []presentClient) []presentClient {
	list := d.clientsSnapshot()
	if len(list) == 0 {
		return dst[:0]
	}
	outMask := outboundPermMask(eventType)
	out := dst[:0]
	for _, c := range list {
		if !c.permissions().allowsMask(outMask) {
			continue
		}
		c.mu.Lock()
		ok := c.authenticated && !c.closed
		p := presenceFromHeartbeat(c.presence)
		c.mu.Unlock()
		if ok {
			out = append(out, presentClient{client: c, presence: p})
		}
	}
	return out
}

// attentionAudience lists the authenticated clients allowed to receive eventType, with their latest presence.
func (d *Daemon) attentionAudience(eventType string) []presentClient {
	list := d.clientsSnapshot()
	if len(list) == 0 {
		return nil
	}
	return d.fillAttentionAudience(eventType, make([]presentClient, 0, len(list)))
}

func computeAudienceNotificationPlan(aud []presentClient, target *attentionTarget, pushEligible bool, now time.Time) notificationPlan {
	recent := -1
	var recentAt time.Time
	for i := range aud {
		s := &aud[i].presence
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

func withAudienceInAppFallback(plan notificationPlan, aud []presentClient, hasPushTarget func() bool) notificationPlan {
	if !plan.shouldPush || hasPushTarget() {
		return plan
	}
	best := -1
	for i := range aud {
		if aud[i].presence.lastActivityAt.IsZero() {
			continue
		}
		if best < 0 || aud[i].presence.lastActivityAt.After(aud[best].presence.lastActivityAt) {
			best = i
		}
	}
	if best >= 0 {
		return notificationPlan{inAppRecipient: best}
	}
	return plan
}

// workspaceMuteAndSnooze reads the workspace once to resolve mute expiry, snooze state, and the workspace record.
func (d *Daemon) workspaceMuteAndSnooze(workspaceID string, now time.Time) (ws protocol.Workspace, hasWS bool, muted bool, snoozed bool) {
	if workspaceID == "" {
		return ws, false, false, false
	}
	w, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil || !ok {
		return ws, false, false, false
	}
	if w.MuteExpired(now) {
		if updated, err := d.changeWorkspace(workspaceID, func(ws *protocol.Workspace) {
			if ws.MuteExpired(now) {
				ws.Muted, ws.MutedUntil = false, nil
			}
		}); err == nil {
			w = updated
		}
	}
	return w, true, w.IsMuted(now), w.IsSnoozed(now)
}

// dispatchSessionAttention routes a session attention signal: every client hears session_attention_required, the one client the plan picks is told to notify, and a push goes to devices whose preferences accept it when nobody is present.
func (d *Daemon) dispatchSessionAttention(sig session.AttentionSignal) {
	audPtr := attentionAudiencePool.Get().(*[]presentClient)
	aud := d.fillAttentionAudience(protocol.MsgSessionAttentionEvent, *audPtr)
	defer func() {
		clear(aud)
		if cap(aud) <= 2048 {
			*audPtr = aud[:0]
			attentionAudiencePool.Put(audPtr)
		}
	}()

	now := time.Now()
	ws, hasWS, wsMuted, wsSnoozed := d.workspaceMuteAndSnooze(sig.Session.WorkspaceID, now)
	sessionMuted := d.sessions.ClearExpiredMute(sig.Session.ID, now)
	muted := wsMuted || sessionMuted
	kind := protocol.NotificationKind{Kind: "session", Reason: sig.Reason, Muted: muted}
	plan := computeAudienceNotificationPlan(aud, &attentionTarget{kind: "session", id: sig.Session.ID}, true, now)
	plan = withAudienceInAppFallback(plan, aud, func() bool { return d.hub.HasAttentionPushTarget(kind) })
	if wakesSnooze(sig.Reason) {
		if hasWS && ws.SnoozedUntil != nil {
			d.wakeWorkspace(sig.Session.WorkspaceID)
		}
	} else if wsSnoozed {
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
		var wsPtr *protocol.Workspace
		if hasWS {
			wsPtr = &ws
		}
		d.finishedNotificationTextWithWorkspace(&n, sig.Session, wsPtr, assistant)
	}
	if preview := protocol.NotificationPreview(sig.Message); preview != "" {
		n.Body = preview
	}
	n = withNotificationAction(n, sig.Session, sig.Reason)
	redactWS := sig.Session.WorkspaceID
	if !hasWS {
		redactWS = ""
	}
	n = d.redactNotification(redactWS, n)

	if plan.shouldPush {
		d.attn.notePushed("session:"+sig.Session.ID, protocol.SessionNotificationID(sig.Session.ID))
		d.goAttention(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = d.hub.SendAttentionPush(ctx, n, kind)
		})
	}

	if len(aud) == 0 {
		return
	}
	nowUTC := now.UTC()
	base := protocol.SessionAttentionEvent{
		SessionID:    sig.Session.ID,
		WorkspaceID:  sig.Session.WorkspaceID,
		Reason:       sig.Reason,
		Timestamp:    nowUTC,
		Notification: n,
		Muted:        muted,
	}
	needNotify := plan.inAppRecipient >= 0 && plan.inAppRecipient < len(aud)
	needSilent := len(aud) > 1 || !needNotify
	frameNotify, frameSilent, _ := marshalSessionAttentionFrames(&base, needNotify, needSilent)
	for i := range aud {
		if plan.inAppRecipient == i && frameNotify != nil {
			aud[i].client.enqueue(websocket.MessageText, frameNotify)
		} else if frameSilent != nil {
			aud[i].client.enqueue(websocket.MessageText, frameSilent)
		}
	}
}

// marshalSessionAttentionFrames encodes SessionAttentionEvent session frames directly into a pooled buffer,
// producing both the notify (shouldNotify:true) and silent (shouldNotify:false) wire frames in a single pass
// without reflection or double marshaling.
func marshalSessionAttentionFrames(base *protocol.SessionAttentionEvent, needNotify, needSilent bool) (frameNotify, frameSilent []byte, err error) {
	if !needNotify && !needSilent {
		return nil, nil, nil
	}
	pe := getSessionEncoder()
	defer putSessionEncoder(pe)

	pe.buf.WriteString(`{"type":"session","payload":{"type":"`)
	pe.buf.WriteString(protocol.MsgSessionAttentionEvent)
	pe.buf.WriteString(`","data":{"sessionId":`)
	if err = pe.writeString(base.SessionID); err != nil {
		return nil, nil, err
	}
	if base.WorkspaceID != "" {
		pe.buf.WriteString(`,"workspaceId":`)
		if err = pe.writeString(base.WorkspaceID); err != nil {
			return nil, nil, err
		}
	}
	pe.buf.WriteString(`,"reason":`)
	if err = pe.writeString(base.Reason); err != nil {
		return nil, nil, err
	}
	pe.buf.WriteString(`,"timestamp":`)
	if y := base.Timestamp.Year(); y >= 0 && y <= 9999 {
		var tsBuf [64]byte
		ts := append(tsBuf[:0], '"')
		ts = base.Timestamp.AppendFormat(ts, time.RFC3339Nano)
		ts = append(ts, '"')
		pe.buf.Write(ts)
	} else {
		if err = pe.writeValue(base.Timestamp); err != nil {
			return nil, nil, err
		}
	}
	pe.buf.WriteString(`,"shouldNotify":`)
	splitPos := pe.buf.Len()

	pe.buf.WriteString(`,"notification":{"title":`)
	if err = pe.writeString(base.Notification.Title); err != nil {
		return nil, nil, err
	}
	pe.buf.WriteString(`,"body":`)
	if err = pe.writeString(base.Notification.Body); err != nil {
		return nil, nil, err
	}
	if len(base.Notification.Data) > 0 {
		pe.buf.WriteString(`,"data":`)
		if !writeSimpleStringAnyMap(pe, base.Notification.Data) {
			if err = pe.writeValue(base.Notification.Data); err != nil {
				return nil, nil, err
			}
		}
	}
	if base.Notification.Action != nil {
		pe.buf.WriteString(`,"action":`)
		if err = pe.writeValue(base.Notification.Action); err != nil {
			return nil, nil, err
		}
	}
	pe.buf.WriteByte('}')
	if base.Muted {
		pe.buf.WriteString(`,"muted":true`)
	}
	pe.buf.WriteString(`}}}`)

	raw := pe.buf.Bytes()
	prefix := raw[:splitPos]
	suffix := raw[splitPos:]
	if needNotify {
		frameNotify = make([]byte, len(prefix)+4+len(suffix))
		n := copy(frameNotify, prefix)
		n += copy(frameNotify[n:], "true")
		copy(frameNotify[n:], suffix)
	}
	if needSilent {
		frameSilent = make([]byte, len(prefix)+5+len(suffix))
		n := copy(frameSilent, prefix)
		n += copy(frameSilent[n:], "false")
		copy(frameSilent[n:], suffix)
	}
	return frameNotify, frameSilent, nil
}

// writeSimpleStringAnyMap encodes a small map[string]any whose values are all strings in sorted key order
// using a stack array, avoiding reflect.New and map-key slice allocations. Returns false if fallback is needed.
func writeSimpleStringAnyMap(pe *pooledSessionEncoder, m map[string]any) bool {
	if len(m) > 8 {
		return false
	}
	var keys [8]string
	n := 0
	for k, v := range m {
		if _, ok := v.(string); !ok {
			return false
		}
		keys[n] = k
		n++
	}
	// Insertion sort for <= 8 keys.
	for i := 1; i < n; i++ {
		cur := keys[i]
		j := i - 1
		for j >= 0 && keys[j] > cur {
			keys[j+1] = keys[j]
			j--
		}
		keys[j+1] = cur
	}
	pe.buf.WriteByte('{')
	for i := 0; i < n; i++ {
		if i > 0 {
			pe.buf.WriteByte(',')
		}
		if err := pe.writeString(keys[i]); err != nil {
			return false
		}
		pe.buf.WriteByte(':')
		if err := pe.writeString(m[keys[i]].(string)); err != nil {
			return false
		}
	}
	pe.buf.WriteByte('}')
	return true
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
	audPtr := attentionAudiencePool.Get().(*[]presentClient)
	aud := d.fillAttentionAudience(protocol.MsgTerminalAttentionEvent, *audPtr)
	defer func() {
		clear(aud)
		if cap(aud) <= 2048 {
			*audPtr = aud[:0]
			attentionAudiencePool.Put(audPtr)
		}
	}()

	now := time.Now()
	ws, hasWS, muted, wsSnoozed := d.workspaceMuteAndSnooze(info.WorkspaceID, now)
	kind := protocol.NotificationKind{Kind: "terminal", Reason: reason, Muted: muted}
	plan := computeAudienceNotificationPlan(aud, &attentionTarget{kind: "terminal", id: info.ID}, true, now)
	plan = withAudienceInAppFallback(plan, aud, func() bool { return d.hub.HasAttentionPushTarget(kind) })
	if reason == protocol.TerminalAttentionNeedsInput {
		if hasWS && ws.SnoozedUntil != nil {
			d.wakeWorkspace(info.WorkspaceID)
		}
	} else if wsSnoozed {
		plan = notificationPlan{inAppRecipient: -1}
	}
	if muted && !kind.NotificationUrgent() {
		plan = notificationPlan{inAppRecipient: -1}
	}
	redactWS := info.WorkspaceID
	if !hasWS {
		redactWS = ""
	}
	redacted := d.redactNotification(redactWS, protocol.AttentionNotification{Title: protocol.TerminalAttentionTitle(reason), Body: info.Title})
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
	if len(aud) == 0 {
		return
	}
	base := protocol.TerminalAttentionEvent{
		ServerID:    d.cfgMgr.ServerID(),
		TerminalID:  info.ID,
		WorkspaceID: info.WorkspaceID,
		Cwd:         info.Cwd,
		Reason:      reason,
		Title:       title,
		Body:        body,
		Muted:       muted,
	}
	var frameSilent, frameNotify []byte
	if plan.inAppRecipient >= 0 && plan.inAppRecipient < len(aud) {
		ev := base
		ev.ShouldNotify = true
		frameNotify, _ = marshalSessionEvent(protocol.MsgTerminalAttentionEvent, &ev)
	}
	if len(aud) > 1 || frameNotify == nil {
		frameSilent, _ = marshalSessionEvent(protocol.MsgTerminalAttentionEvent, &base)
	}
	for i := range aud {
		if plan.inAppRecipient == i && frameNotify != nil {
			aud[i].client.enqueue(websocket.MessageText, frameNotify)
		} else if frameSilent != nil {
			aud[i].client.enqueue(websocket.MessageText, frameSilent)
		}
	}
}
