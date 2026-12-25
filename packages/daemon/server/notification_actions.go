//go:build !js

package server

import (
	"context"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// notificationOperationLimit is the longest operation a permission notification shows in full; a longer one gets no Allow button, as the user could not read all of what they allow.
const notificationOperationLimit = 220

// highRiskCommand matches commands a notification never offers to allow (Cindy's notification actions): deleting recursively or by force, running as root, rewriting history, wiping disks and piping downloads into a shell. These are approved in the app only.
var highRiskCommand = regexp.MustCompile(`(?i)(\brm\s+-\S*[rf]|\brm\b.*--(recursive|force)\b|\bsudo\b|\bdoas\b|\bmkfs|\bdd\s+if=|\bshutdown\b|\breboot\b|\bgit\s+push\b.*(--force|\s-f\b|\s\+)|\bgit\s+reset\s+--hard\b|\bgit\s+clean\s+-\S*f|\bchmod\s+-R\b|\bchown\s+-R\b|\b(curl|wget)\b.*\|\s*(sudo\s+)?(ba|z|fi)?sh\b|>\s*/dev/(sd|disk|nvme|hd)|:\(\)\s*\{)`)

func isHighRiskCommand(op string) bool { return highRiskCommand.MatchString(op) }

// buildNotificationAction ports Cindy's notification action rules: a finished session's notification offers a reply; a waiting session's offers Allow once / Deny, or a question's options, only while exactly one request waits, so a press cannot answer a different one. A permission also needs a plain operation (a command or a file path) short enough to show in full and not high-risk; a question needs to be a single, single-choice one, and its options show as buttons only within the button limits, else it offers only a reply. Errors and plan reviews offer nothing.
func buildNotificationAction(a protocol.SessionSnapshot, reason string) *protocol.NotificationAction {
	switch reason {
	case protocol.AttentionFinished:
		return &protocol.NotificationAction{Kind: protocol.NotificationActionReply}
	case protocol.AttentionPermission:
	default:
		return nil
	}
	if len(a.PendingPermissions)+len(a.PendingQuestions) != 1 {
		return nil
	}
	if len(a.PendingPermissions) == 1 {
		p := a.PendingPermissions[0]
		op := protocol.PermissionOperationText(p)
		if op == "" || utf8.RuneCountInString(op) > notificationOperationLimit || isHighRiskCommand(op) {
			return nil
		}
		return &protocol.NotificationAction{Kind: protocol.NotificationActionPermission, RequestID: p.ID, OperationText: op}
	}
	q := a.PendingQuestions[0]
	if q.Kind != "question" || len(q.Questions) != 1 || q.Questions[0].MultiSelect {
		return nil
	}
	act := &protocol.NotificationAction{Kind: protocol.NotificationActionQuestion, RequestID: q.ID}
	opts := q.Questions[0].Options
	if len(opts) == 0 || len(opts) > protocol.NotificationActionMaxOptions {
		return act
	}
	labels := make([]string, 0, len(opts))
	for _, o := range opts {
		if o.Label == "" || utf8.RuneCountInString(o.Label) > protocol.NotificationActionMaxOptionRunes {
			return act
		}
		labels = append(labels, o.Label)
	}
	act.Options = labels
	return act
}

// withNotificationAction attaches the action a session's notification may carry. A permission's body becomes the tool and its full operation, verbatim, so what the user reads is exactly what Allow once allows.
func withNotificationAction(n protocol.AttentionNotification, a protocol.SessionSnapshot, reason string) protocol.AttentionNotification {
	act := buildNotificationAction(a, reason)
	if act == nil {
		return n
	}
	n.Action = act
	if act.Kind == protocol.NotificationActionPermission {
		n.Body = act.OperationText
		if tool := a.PendingPermissions[0].ToolName; tool != "" {
			n.Body = tool + " - " + act.OperationText
		}
	}
	return n
}

// --- Push retirement ---

// notePushed remembers that a push went out for target ("session:<id>" or "terminal:<id>") under notificationID, so the push can be retired once the attention clears.
func (r *attentionRouter) notePushed(target, notificationID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pushed == nil {
		r.pushed = make(map[string]string)
	}
	r.pushed[target] = notificationID
}

// takePushed returns and forgets the notification pushed for target, if one was.
func (r *attentionRouter) takePushed(target string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.pushed[target]
	delete(r.pushed, target)
	return id, ok
}

// retireSessionPush sends push devices a dismissal for the session's pushed notification once the session no longer needs attention: its finish was read or its permission or question answered, on any client.
func (d *Daemon) retireSessionPush(snap protocol.SessionSnapshot) {
	if snap.AttentionRequired {
		return
	}
	if id, ok := d.attn.takePushed("session:" + snap.ID); ok {
		d.sendDismissPush(id)
	}
}

// retireTerminalPush is retireSessionPush for a terminal whose attention cleared.
func (d *Daemon) retireTerminalPush(terminalID string) {
	if id, ok := d.attn.takePushed("terminal:" + terminalID); ok {
		d.sendDismissPush(id)
	}
}

func (d *Daemon) sendDismissPush(notificationID string) {
	d.goAttention(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = d.hub.SendDismissPush(ctx, notificationID, map[string]any{"serverId": d.cfgMgr.ServerID()})
	})
}
