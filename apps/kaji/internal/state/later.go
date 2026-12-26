package state

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SendLater takes the message in sessionID's composer and has the host send it at the given time. A message the host does not take comes back to the composer.
func (s *AppState) SendLater(sessionID string, at time.Time) {
	if sessionID == "" || sessionID != s.SelectedSessionID.GetUntracked() {
		return
	}
	text := strings.TrimSpace(s.ComposerDraft.GetUntracked())
	attachments := append([]protocol.SessionAttachment(nil), s.PendingAttachments.GetUntracked()...)
	if text == "" && len(attachments) == 0 {
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if !ValidCustomSnooze(at, time.Now()) {
		s.NotifyError(locales.InboxSnoozeInvalid(s.Scope))
		return
	}
	s.EndDictation()
	key := s.Chat.ActiveDraftKey()
	s.ComposerDraft.Set("")
	s.PendingAttachments.Set(nil)
	s.callLater(func(ctx context.Context) (protocol.SessionSnapshot, error) {
		return cl.SendLater(ctx, protocol.LaterAddRequest{SessionID: sessionID, Text: text, Attachments: attachments, SendAt: at})
	}, cl, nil, func() { s.Chat.RestoreDraft(key, text, attachments) })
}

// SendLaterNow sends a message that waits for its time at once.
func (s *AppState) SendLaterNow(sessionID, id string) {
	if cl := s.Client(); cl != nil {
		s.changeLater(cl, sessionID, id, protocol.LaterSendNow, nil)
	}
}

// EditLater withdraws a message that waits for its time and puts it back into the session's composer.
func (s *AppState) EditLater(sessionID string, msg protocol.LaterMessage) {
	if cl := s.Client(); cl != nil {
		key := s.Chat.SessionDraftKey(sessionID)
		s.changeLater(cl, sessionID, msg.ID, protocol.LaterWithdraw, func() { s.Chat.RestoreDraft(key, msg.Text, msg.Attachments) })
	}
}

// WithdrawLater withdraws a message that waits for its time and offers to put it back into the session's composer.
func (s *AppState) WithdrawLater(sessionID string, msg protocol.LaterMessage) {
	cl := s.Client()
	if cl == nil {
		return
	}
	key := s.Chat.SessionDraftKey(sessionID)
	s.changeLater(cl, sessionID, msg.ID, protocol.LaterWithdraw, func() {
		restored := false
		s.Toasts.Show(ui.ToastContent{
			ID:          "later-withdrawn-" + msg.ID,
			Title:       locales.LaterWithdrawn(s.Scope),
			Description: clipRunes(LaterPreview(msg), 60),
			Action:      locales.QueueRestore(s.Scope),
			OnAction: func() {
				if !restored {
					restored = true
					s.Chat.RestoreDraft(key, msg.Text, msg.Attachments)
				}
			},
		})
	})
}

// LaterPreview is a waiting message on one line: its text, or its files' names when it has none.
func LaterPreview(msg protocol.LaterMessage) string {
	if text := strings.Join(strings.Fields(msg.Text), " "); text != "" {
		return text
	}
	names := make([]string, 0, len(msg.Attachments))
	for _, a := range msg.Attachments {
		names = append(names, a.Name)
	}
	return strings.Join(names, " · ")
}

func (s *AppState) changeLater(cl *client.Client, sessionID, id, action string, done func()) {
	s.callLater(func(ctx context.Context) (protocol.SessionSnapshot, error) {
		return cl.ChangeLater(ctx, protocol.LaterChangeRequest{SessionID: sessionID, MessageID: id, Action: action})
	}, cl, done, nil)
}

// callLater runs one request about waiting messages off the UI thread, then done or failed on it.
func (s *AppState) callLater(call func(context.Context) (protocol.SessionSnapshot, error), cl *client.Client, done, failed func()) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ag, err := call(ctx)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				if failed != nil {
					failed()
				}
				return
			}
			if s.Client() == cl {
				s.upsertSession(ag)
			}
			if done != nil {
				done()
			}
		})
	}()
}
