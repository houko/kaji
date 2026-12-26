package state

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MessageEdit is a sent message being changed in its session's composer. Seq is the message's sequence, and Saved the draft the composer goes back to.
type MessageEdit struct {
	Seq   int64              `json:"seq"`
	Saved ComposerDraftEntry `json:"saved"`
}

// MessageResend is a message to go out in the place of the one with sequence Seq: the conversation goes back to before that one first. Edit says that it comes from the composer, which changes a sent message.
type MessageResend struct {
	SessionID   string
	Seq         int64
	Text        string
	Attachments []protocol.SessionAttachment
	Edit        bool
}

// SentText is a sent message as the user wrote it, without the mark of one that joined a running turn.
func SentText(row protocol.TimelineRow) string { return strings.TrimPrefix(row.Item.Text, "[Steer] ") }

// EditingMessage reports whether the session's composer changes a sent message (tracked).
func (u *ChatUXState) EditingMessage(sessionID string) bool {
	_, ok := u.edits.Get()[hostDraftKey(u.app.ActiveHostID.Get(), "session:"+sessionID)]
	return ok
}

func (u *ChatUXState) edit(key string) (MessageEdit, bool) {
	e, ok := core.Untracked(u.app.Scope, u.edits.Get)[key]
	return e, ok
}

// setEdit keeps the edit of composer key, or drops it when e is nil. It is stored, so the saved draft outlives the app.
func (u *ChatUXState) setEdit(key string, e *MessageEdit) {
	if e == nil {
		if _, ok := core.Untracked(u.app.Scope, u.edits.Get)[key]; !ok {
			return
		}
	}
	_ = u.edits.Update(func(cur map[string]MessageEdit) map[string]MessageEdit {
		next := maps.Clone(cur)
		if next == nil {
			next = map[string]MessageEdit{}
		}
		if e == nil {
			delete(next, key)
		} else {
			next[key] = *e
		}
		return next
	})
}

// EditMessage puts a sent message into its session's composer to change it. What was written there waits until the edit is sent or left.
func (u *ChatUXState) EditMessage(sessionID string, row protocol.TimelineRow) {
	key := u.SessionDraftKey(sessionID)
	e, editing := u.edit(key)
	if !editing {
		e.Saved = u.Draft(key)
	}
	e.Seq = row.Sequence
	u.setEdit(key, &e)
	u.applyReplacement(DraftReplacement{Key: key, Entry: ComposerDraftEntry{Text: SentText(row), Attachments: row.Item.Attachments}})
}

// CancelEdit leaves the session's edit: its composer is as it was before.
func (u *ChatUXState) CancelEdit(sessionID string) { u.endEdit(u.SessionDraftKey(sessionID)) }

func (u *ChatUXState) endEdit(key string) {
	if e, ok := u.edit(key); ok {
		u.setEdit(key, nil)
		u.applyReplacement(DraftReplacement{Key: key, Entry: e.Saved})
	}
}

// sendEdit sends text in the place of the message composer key changes, unless a file is still on its way into it. It reports whether that composer changes one.
func (s *AppState) sendEdit(key, sessionID, text string, attachments []protocol.SessionAttachment) bool {
	e, ok := s.Chat.edit(key)
	if ok && !s.Chat.waitsForUpload(key) {
		s.ResendMessage(MessageResend{SessionID: sessionID, Seq: e.Seq, Text: text, Attachments: attachments, Edit: true})
	}
	return ok
}

// ResendMessage sends r in the place of an earlier message. It asks first when that stops a running turn, or takes later messages out of the conversation without the composer having said so.
func (s *AppState) ResendMessage(r MessageResend) {
	rows := s.TimelineSignal(r.SessionID).GetUntracked()
	at := slices.IndexFunc(rows, func(row protocol.TimelineRow) bool { return row.Sequence == r.Seq })
	a := s.sessionUntracked(r.SessionID)
	switch {
	case s.Client() == nil:
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
	case at < 0 && len(rows) > 0 && rows[0].Sequence < r.Seq:
		// An earlier try, or another device, has taken the conversation back past it.
		if r.Edit {
			key := s.Chat.SessionDraftKey(r.SessionID)
			s.Chat.endEdit(key)
			s.Chat.RestoreDraft(key, r.Text, r.Attachments)
		}
		s.NotifyError(locales.MessageGone(s.Scope))
	case a != nil && len(a.QueuedMessages) > 0:
		// The waiting ones would start as the conversation goes back, ahead of this one.
		s.NotifyError(locales.MessageBehindQueue(s.Scope))
	case a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing),
		!r.Edit && at >= 0 && slices.ContainsFunc(rows[at+1:], func(row protocol.TimelineRow) bool { return row.Item.Type == protocol.TimelineUserMessage }):
		s.Chat.PendingResend.Set(&r)
	default:
		s.resend(r)
	}
}

// ConfirmResend sends the message the user was asked about.
func (s *AppState) ConfirmResend() {
	r := s.Chat.PendingResend.GetUntracked()
	s.Chat.PendingResend.Set(nil)
	if r != nil {
		s.resend(*r)
	}
}

// resend takes the conversation back to before the message r replaces and sends r. The files stay as they are. An edit that cannot go back opens again, and a message that cannot go out after that waits in the composer.
func (s *AppState) resend(r MessageResend) {
	cl, u := s.Client(), s.Chat
	key, host := u.SessionDraftKey(r.SessionID), s.ActiveHostID.GetUntracked()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if u.resending[key] {
		return
	}
	u.resending[key] = true
	if r.Edit {
		u.endEdit(key)
	}
	messageID := newClientMessageID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rewindTimeout)
		defer cancel()
		_, err := cl.RewindSession(ctx, protocol.RewindSessionRequest{SessionID: r.SessionID, ToSequence: r.Seq, Mode: "conversation"})
		s.LoadTimeline(r.SessionID)
		s.Scope.Post(func() {
			delete(u.resending, key)
			if err != nil {
				s.NotifyError(err.Error())
				if r.Edit {
					u.setEdit(key, &MessageEdit{Seq: r.Seq, Saved: u.Draft(key)})
					u.applyReplacement(DraftReplacement{Key: key, Entry: ComposerDraftEntry{Text: r.Text, Attachments: r.Attachments}})
				}
				return
			}
			fail := func(err error) {
				s.Scope.Post(func() {
					if outboxRetryable(err) {
						s.Outbox.Enqueue(host, OutboxEntry{ID: messageID, SessionID: r.SessionID, Text: r.Text, Attachments: r.Attachments})
						return
					}
					s.NotifyError(err.Error())
					u.RestoreDraft(key, r.Text, r.Attachments)
				})
			}
			if s.ActiveHostID.GetUntracked() != host {
				fail(errors.New(locales.DaemonNotConnected(s.Scope)))
				return
			}
			go s.sendSessionMessage(r.SessionID, r.Text, r.Attachments, messageID, fail)
		})
	}()
}

// rewindTimeout is longer than a plain request's: a rewind can start the provider's own tooling, and git may have many files to write.
const rewindTimeout = 5 * time.Minute
