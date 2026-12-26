package state

import (
	"bytes"
	"context"
	"encoding/base64"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// A list of a host that was asked for before an answer was through does not bring back what was answered.
func TestAnsweredPermissionDoesNotComeBackWithAnOlderList(t *testing.T) {
	for name, answerFirst := range map[string]bool{"the list comes before the answer is through": false, "the list comes after it": true} {
		t.Run(name, func(t *testing.T) {
			waiting := []protocol.SessionSnapshot{{ID: "far", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}}}
			s, d, q := newPromptTestState(t)
			s.RemoteSessions.Set(map[string]RemoteHost{"studio": {ID: "studio", Hub: true, Status: RemoteOnline, Sessions: slices.Clone(waiting)}})
			pending := func() int {
				return len(s.RemoteSessions.GetUntracked()["studio"].Sessions[0].PendingPermissions)
			}
			next := func(want string) protocol.SessionMessage {
				t.Helper()
				var req protocol.HostRouteCallRequest
				sm := d.next(t, &req)
				if req.Type != want {
					t.Fatalf("asked for %s, want %s", req.Type, want)
				}
				return sm
			}
			s.pollRemoteHost("studio")
			d.answerWith(next(protocol.MsgFetchWorkspacesReq), []protocol.Workspace{})
			list := next(protocol.MsgFetchSessionsReq)
			s.ResolvePermission("far", "p", protocol.PermissionAllowOnce)
			answer := next(protocol.MsgPermissionRespReq)
			if answerFirst {
				d.answerWith(answer, protocol.SessionSnapshot{})
				q.drainUntil(t, "the answer", func() bool {
					sent := s.remoteSessions.answers["studio"]
					return len(sent) == 1 && sent[0].through
				})
			}
			waiting[0].Title = "At work"
			d.answerWith(list, waiting)
			if answerFirst {
				// The host is listed again right away.
				q.drainUntil(t, "the list", func() bool { return len(d.requests) > 0 })
			} else {
				q.drainUntil(t, "the list", func() bool { return !s.remoteSessions.inFlight["studio"] })
			}
			if pending() != 0 {
				t.Fatal("the answered permission is there again")
			}
			if got := s.RemoteSessions.GetUntracked()["studio"].Sessions[0].Title; got != "At work" {
				t.Errorf("the rest of the list was not taken: %q", got)
			}
			if !answerFirst {
				d.answerWith(answer, protocol.SessionSnapshot{})
				q.drainUntil(t, "the answer", func() bool { return len(d.requests) > 0 })
			}
			d.answerWith(next(protocol.MsgFetchWorkspacesReq), []protocol.Workspace{})
			d.answerWith(next(protocol.MsgFetchSessionsReq), []protocol.SessionSnapshot{{ID: "far", Title: "Done"}})
			q.drainUntil(t, "the new list", func() bool { return s.RemoteSessions.GetUntracked()["studio"].Sessions[0].Title == "Done" })
		})
	}
}

// Files attached to a question of another computer travel with the answer, up to what a message holds.
func TestFilesReachAQuestionOfAnotherComputer(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
	question := protocol.SessionQuestionRequest{ID: "q", SessionID: "far", Questions: []protocol.SessionQuestionItem{{Header: "Look", Options: []protocol.SessionQuestionOption{{Label: "Light"}}}}}
	ag := protocol.SessionSnapshot{ID: "far", PendingQuestions: []protocol.SessionQuestionRequest{question}}
	s.RemoteSessions.Set(map[string]RemoteHost{"studio": {ID: "studio", Hub: true, Status: RemoteOnline, Sessions: []protocol.SessionSnapshot{ag}}})
	card := SlotCard{Kind: SlotQuestion, HostID: "studio", Session: ag, Question: question}
	draft := card.DraftQuestion()
	attach := func(name string, data []byte) {
		s.AttachQuestionPasted(draft.SessionID, draft.ID, "Look", core.PasteEvent{Files: []core.PastedFile{{Name: name, MIME: "image/png", Data: data}}})
	}
	attach("one.png", []byte("one"))
	attach("two.png", []byte("two"))
	attach("three.png", make([]byte, remoteQuestionAttachmentBytes))
	if !s.ApproveCard(card, false) {
		t.Fatal("the answer was not sent")
	}
	var req struct {
		Data protocol.QuestionAnswerRequest `json:"data"`
	}
	d.next(t, &req)
	got := req.Data.Attachments["Look"]
	if len(got) != 2 {
		t.Fatalf("sent %+v", got)
	}
	for i, name := range []string{"one", "two"} {
		if got[i].Name != name+".png" || got[i].Path != "" || got[i].Data != base64.StdEncoding.EncodeToString([]byte(name)) {
			t.Errorf("sent %+v", got[i])
		}
	}
}

// A file for a question of another computer is kept while the app has no connection to its own daemon, which the file does not go through.
func TestFileIsKeptForAQuestionOfAnotherComputerWithoutAConnection(t *testing.T) {
	s, _, _ := newPromptTestState(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
	s.mu.Lock()
	s.client = nil
	s.mu.Unlock()
	question := protocol.SessionQuestionRequest{ID: "q", SessionID: "far", Questions: []protocol.SessionQuestionItem{{Header: "Look"}}}
	ag := protocol.SessionSnapshot{ID: "far", PendingQuestions: []protocol.SessionQuestionRequest{question}}
	s.RemoteSessions.Set(map[string]RemoteHost{"studio": {ID: "studio", Status: RemoteOnline, Sessions: []protocol.SessionSnapshot{ag}}})
	draft := SlotCard{Kind: SlotQuestion, HostID: "studio", Session: ag, Question: question}.DraftQuestion()
	s.AttachQuestionPasted(draft.SessionID, draft.ID, "Look", core.PasteEvent{Files: []core.PastedFile{{Name: "one.png", MIME: "image/png", Data: []byte("one")}}})
	if got := s.QuestionAttachments(draft.ID, "Look"); len(got) != 1 || got[0].Name != "one.png" {
		t.Fatalf("the question keeps %+v", got)
	}
}

// timedDaemon is a promptDaemon that notes how long each answer to a question may take to be sent.
type timedDaemon struct {
	*promptDaemon
	given chan time.Duration
}

func (d *timedDaemon) Write(ctx context.Context, kind websocket.MessageType, data []byte) error {
	if bytes.Contains(data[:min(1024, len(data))], []byte(protocol.MsgSessionQuestionAnswerReq)) {
		end, _ := ctx.Deadline()
		d.given <- time.Until(end)
	}
	return d.promptDaemon.Write(ctx, kind, data)
}

// The files of an answer cross two uplinks, which takes minutes on an ordinary one. Lists that come or fail meanwhile change nothing for the host.
func TestFilesReachAQuestionOverASlowLink(t *testing.T) {
	s, _, q := newPromptTestState(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
	d := &promptDaemon{toClient: make(chan []byte, 16), requests: make(chan protocol.SessionMessage, 16), done: make(chan struct{})}
	timed := &timedDaemon{promptDaemon: d, given: make(chan time.Duration, 1)}
	cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return timed, nil }}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	s.mu.Lock()
	s.client = cl
	s.mu.Unlock()
	question := protocol.SessionQuestionRequest{ID: "q", SessionID: "far", Questions: []protocol.SessionQuestionItem{{Header: "Look"}}}
	ag := protocol.SessionSnapshot{ID: "far", PendingQuestions: []protocol.SessionQuestionRequest{question}}
	s.RemoteSessions.Set(map[string]RemoteHost{"studio": {ID: "studio", Hub: true, Status: RemoteOnline, Sessions: []protocol.SessionSnapshot{ag}}})
	card := SlotCard{Kind: SlotQuestion, HostID: "studio", Session: ag, Question: question}
	draft := card.DraftQuestion()
	s.AttachQuestionPasted(draft.SessionID, draft.ID, "Look", core.PasteEvent{Files: []core.PastedFile{{Name: "film.mov", MIME: "video/quicktime", Data: make([]byte, remoteQuestionAttachmentBytes)}}})
	if !s.ApproveCard(card, false) {
		t.Fatal("the answer was not sent")
	}
	// 1 Mbit/s for the 14 MB that they are in the message, twice.
	if got := <-timed.given; got < 220*time.Second {
		t.Errorf("the answer may take %s", got)
	}

	var req protocol.HostRouteCallRequest
	d.next(t, &req)
	s.pollRemoteHost("studio")
	d.answer(d.next(t, &req), protocol.SessionSnapshot{}, "too slow")
	q.drainUntil(t, "the list", func() bool { return !s.remoteSessions.inFlight["studio"] })
	if got := s.RemoteSessions.GetUntracked()["studio"].Status; got != RemoteOnline {
		t.Errorf("the host is %v while an answer is on its way to it", got)
	}
}
