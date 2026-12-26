package state

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// notificationReply is the ID of a notification's reply action or of one of a question's options. It says all that answering takes, as the choice may be what starts the app again. The notification's own ID names the session.
type notificationReply struct {
	// Window is the window that showed the notification (AppState.replyWindow).
	Window string `json:"window"`
	Host   string `json:"host"`
	// Question is the pending question that is answered, empty for the reply to a finished session, and Option the label of the option the action stands for, empty for typed text.
	Question string `json:"question,omitempty"`
	Option   string `json:"option,omitempty"`
}

// replyWindows are the open windows of this process that showed a notification with a reply action.
var replyWindows sync.Map

// offerReply lets n answer a finished session with the next message, or a pending question with one of its options or typed text, where the platform's notifications can.
func (s *AppState) offerReply(ev protocol.SessionAttentionEvent, n *core.Notification) {
	act := ev.Notification.Action
	if act == nil || act.Kind != protocol.NotificationActionReply && (act.Kind != protocol.NotificationActionQuestion || act.RequestID == "") {
		return
	}
	cx := s.Scope
	var buttons, reply bool
	var os core.OS
	cx.Untrack(func() {
		buttons, reply, os = cx.Env().CanNotificationActions(), cx.Env().CanNotificationReply(), cx.Env().OS()
	})
	if !buttons {
		return
	}
	if s.replyWindow == "" {
		window := uuid.NewString()
		s.replyWindow = window
		replyWindows.Store(window, true)
		cx.Cleanup(func() { replyWindows.Delete(window) })
	}
	id := func(option string) string {
		b, _ := json.Marshal(notificationReply{Window: s.replyWindow, Host: s.ActiveHostID.GetUntracked(), Question: act.RequestID, Option: option})
		return string(b)
	}
	// A question whose options do not all fit takes typed text only, as the ones left out could not be told from the notification.
	if len(act.Options) <= notificationButtons(os) {
		for _, option := range act.Options {
			if a := (core.NotificationAction{ID: id(option), Title: option}); !slices.Contains(n.Actions, a) {
				n.Actions = append(n.Actions, a)
			}
		}
	}
	if reply && !act.OptionsOnly {
		n.Actions = append(n.Actions, core.NotificationAction{ID: id(""), Title: locales.HomeReply(cx), Reply: true, ReplyPlaceholder: locales.HomeReplyPlaceholder(cx)})
	}
}

// notificationButtons is how many buttons a notification shows on os; the platform leaves out the rest.
func notificationButtons(os core.OS) int {
	switch os {
	case core.OSAndroid:
		return 3
	case core.OSWindows:
		return 5
	}
	return protocol.NotificationActionMaxOptions
}

// takesReply reports whether this window answers the reply actions of window: its own, and as the main window those of windows that are gone, closed or of an earlier run.
func (s *AppState) takesReply(window string, main bool) bool {
	if window == s.replyWindow {
		return true
	}
	_, open := replyWindows.Load(window)
	return main && !open
}

// answerNotificationReply sends the session what the user chose or typed on its notification. It reports whether r is such a choice, whichever window answers it.
func (s *AppState) answerNotificationReply(r core.NotificationResponse, main bool) bool {
	var a notificationReply
	if !strings.HasPrefix(r.ActionID, "{") || json.Unmarshal([]byte(r.ActionID), &a) != nil || a.Window == "" {
		return false
	}
	sessionID, ok := strings.CutPrefix(r.NotificationID, protocol.SessionNotificationID(""))
	if !ok {
		return false
	}
	if !s.takesReply(a.Window, main) {
		return true
	}
	text := strings.TrimSpace(r.Text)
	switch {
	case a.Question != "":
		s.answerNotificationQuestion(sessionID, a, text)
	case text != "":
		s.sendNotificationReply(sessionID, a.Host, text)
	}
	return true
}

// sendNotificationReply sends text to a session of host through the outbox, which keeps it until the host answers.
func (s *AppState) sendNotificationReply(sessionID, host, text string) {
	s.Outbox.Enqueue(host, OutboxEntry{ID: newClientMessageID(), SessionID: sessionID, Text: text})
}

// answerNotificationQuestion answers a pending question while it still waits. Text typed for one that was answered meanwhile, or whose host is away, reaches the session as a message instead.
func (s *AppState) answerNotificationQuestion(sessionID string, a notificationReply, text string) {
	missed := func(why string) {
		if text != "" {
			s.sendNotificationReply(sessionID, a.Host, text)
			return
		}
		s.NotifyError(why)
	}
	cl := s.clientOf(a.Host)
	if cl == nil {
		missed(locales.NotifyActionNotDelivered(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		session, err := cl.GetSession(ctx, sessionID)
		s.Scope.Post(func() {
			if err != nil || s.Client() != cl {
				missed(locales.NotifyActionNotDelivered(s.Scope))
				return
			}
			req, ok := notificationAnswer(session, a, text)
			if !ok {
				missed(locales.NotifyActionStale(s.Scope))
				return
			}
			s.AnswerQuestion(req)
		})
	}()
}

// notificationAnswer is the answer to the pending question that a names, as the question's form gives it: the option under the question's key, or typed text as the form's notes. It is not ok when the question no longer waits as the notification showed it.
func notificationAnswer(session protocol.SessionSnapshot, a notificationReply, text string) (protocol.QuestionAnswerRequest, bool) {
	i := slices.IndexFunc(session.PendingQuestions, func(q protocol.SessionQuestionRequest) bool { return q.ID == a.Question })
	if i < 0 || len(session.PendingQuestions[i].Questions) != 1 {
		return protocol.QuestionAnswerRequest{}, false
	}
	item := session.PendingQuestions[i].Questions[0]
	req := protocol.QuestionAnswerRequest{SessionID: session.ID, QuestionID: a.Question, Approved: true}
	switch {
	case a.Option == "" && text != "" && !item.OptionsOnly:
		req.Answers = map[string]string{protocol.QuestionNotes: text}
	case a.Option != "" && slices.ContainsFunc(item.Options, func(o protocol.SessionQuestionOption) bool { return o.Label == a.Option }):
		req.Answers = map[string]string{QuestionAnswerKey(item): a.Option}
	default:
		return protocol.QuestionAnswerRequest{}, false
	}
	return req, true
}
