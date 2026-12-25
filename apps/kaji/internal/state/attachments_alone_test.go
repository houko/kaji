package state

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// promptDaemon is a relay.Transport that hands each request to the test, which answers it.
type promptDaemon struct {
	toClient chan []byte
	requests chan protocol.SessionMessage
	done     chan struct{}
	// uploads are the file uploads the client has finished sending, and frames the daemon's answers to them.
	uploads chan uint32
	frames  chan []byte
	// features are what the daemon says it can do.
	features protocol.ServerFeatures
}

func (d *promptDaemon) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case b := <-d.toClient:
		return websocket.MessageText, b, nil
	case b := <-d.frames:
		return websocket.MessageBinary, b, nil
	case <-d.done:
		return 0, nil, errors.New("closed")
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (d *promptDaemon) Write(_ context.Context, kind websocket.MessageType, data []byte) error {
	if kind == websocket.MessageBinary {
		if f, err := protocol.DecodeFileTransferFrame(data); err == nil && f.Opcode == protocol.FileOpEnd {
			d.uploads <- f.StreamID
		}
		return nil
	}
	var env protocol.Envelope
	if json.Unmarshal(data, &env) != nil {
		return nil
	}
	switch env.Type {
	case protocol.EnvelopeHello:
		info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake", Features: d.features})
		d.send(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
	case protocol.EnvelopeSession:
		var sm protocol.SessionMessage
		if json.Unmarshal(env.Payload, &sm) == nil {
			d.requests <- sm
		}
	}
	return nil
}

func (d *promptDaemon) Close(websocket.StatusCode, string) error {
	select {
	case <-d.done:
	default:
		close(d.done)
	}
	return nil
}

func (d *promptDaemon) send(env protocol.Envelope) {
	b, _ := json.Marshal(env)
	d.toClient <- b
}

// next returns the next request, decoding its data into out.
func (d *promptDaemon) next(t *testing.T, out any) protocol.SessionMessage {
	t.Helper()
	select {
	case sm := <-d.requests:
		if err := json.Unmarshal(sm.Data, out); err != nil {
			t.Fatal(err)
		}
		return sm
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was sent")
		return protocol.SessionMessage{}
	}
}

// upload waits for a file upload and takes it, or refuses it when refusal is not empty.
func (d *promptDaemon) upload(t *testing.T, refusal string) {
	t.Helper()
	select {
	case id := <-d.uploads:
		op := protocol.FileOpEnd
		if refusal != "" {
			op = protocol.FileOpError
		}
		d.frames <- protocol.EncodeFileTransferFrame(op, id, []byte(refusal))
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was uploaded")
	}
}

// answer replies to req with ag, or refuses it when refusal is not empty.
func (d *promptDaemon) answer(req protocol.SessionMessage, ag protocol.SessionSnapshot, refusal string) {
	if refusal == "" {
		d.answerWith(req, ag)
		return
	}
	d.reply(protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: req.RequestID, Error: refusal})
}

// answerWith replies to req with data.
func (d *promptDaemon) answerWith(req protocol.SessionMessage, data any) {
	b, _ := json.Marshal(data)
	d.reply(protocol.SessionMessage{Type: req.Type, RequestID: req.RequestID, Data: b})
}

func (d *promptDaemon) reply(sm protocol.SessionMessage) {
	payload, _ := json.Marshal(sm)
	d.send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
}

// newPromptTestState is the composer's state connected to a promptDaemon, with the session se-1 on screen.
func newPromptTestState(t *testing.T) (*AppState, *promptDaemon, *postQueue) {
	t.Helper()
	return newPromptTestStateOn(t, protocol.ServerFeatures{})
}

// newPromptTestStateOn is newPromptTestState on a daemon with features.
func newPromptTestStateOn(t *testing.T, features protocol.ServerFeatures) (*AppState, *promptDaemon, *postQueue) {
	t.Helper()
	q := &postQueue{}
	s := newComposerTestStateOn(mapBackend{}, q.post)
	s.Outbox = newOutboxState(s.Scope, s)
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1"}, {ID: "se-2", WorkspaceID: "ws-1"}})
	s.SelectedSessionID.Set("se-1")
	return s, connectPromptDaemon(t, s, features), q
}

// connectPromptDaemon connects s to a new promptDaemon with features, as after a reconnect.
func connectPromptDaemon(t *testing.T, s *AppState, features protocol.ServerFeatures) *promptDaemon {
	t.Helper()
	d := &promptDaemon{toClient: make(chan []byte, 16), requests: make(chan protocol.SessionMessage, 16), done: make(chan struct{}), uploads: make(chan uint32, 16), frames: make(chan []byte, 16), features: features}
	cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return d, nil }}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	s.mu.Lock()
	s.client, s.clientHostID = cl, "local"
	s.mu.Unlock()
	return d
}

func (q *postQueue) drainUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		q.drain()
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("waited in vain for " + what)
		}
	}
}

func TestAttachmentsAreSentAlone(t *testing.T) {
	shot := []protocol.SessionAttachment{{Type: "image", Name: "error.png", Path: "error.png", MimeType: "image/png"}}
	sent := func(t *testing.T, got protocol.SendSessionMessageRequest, session string) {
		t.Helper()
		if got.SessionID != session || got.Text != "" || len(got.Attachments) != 1 || got.Attachments[0].Name != "error.png" || got.ClientMessageID == "" {
			t.Fatalf("sent %+v", got)
		}
	}

	t.Run("composer", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.PendingAttachments.Set(shot)
		s.SendPrompt(" ")
		if n := len(s.PendingAttachments.GetUntracked()); n != 0 {
			t.Fatalf("%d attachments stayed in the composer", n)
		}
		var req protocol.SendSessionMessageRequest
		sm := d.next(t, &req)
		sent(t, req, "se-1")
		d.answer(sm, protocol.SessionSnapshot{}, "the session is closed")
		q.drainUntil(t, "the attachment to come back", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
	})

	t.Run("split composer", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.SplitSessionID.Set("se-2")
		s.SplitPane.Set(PaneSessionChat)
		s.SplitAttachments.Set(shot)
		s.SendSplitPrompt("")
		if n := len(s.SplitAttachments.GetUntracked()); n != 0 {
			t.Fatalf("%d attachments stayed in the split composer", n)
		}
		var req protocol.SendSessionMessageRequest
		sm := d.next(t, &req)
		sent(t, req, "se-2")
		d.answer(sm, protocol.SessionSnapshot{}, "the session is closed")
		q.drainUntil(t, "the attachment to come back", func() bool { return len(s.SplitAttachments.GetUntracked()) == 1 })
	})

	t.Run("new session", func(t *testing.T) {
		s, d, q := newPromptTestState(t)
		s.SelectedSessionID.Set("")
		s.PendingAttachments.Set(shot)
		s.SendPrompt("")
		var create protocol.CreateSessionRequest
		sm := d.next(t, &create)
		if sm.Type != protocol.MsgCreateSessionReq || create.IdempotencyKey == "" {
			t.Fatalf("sent %s %+v", sm.Type, create)
		}
		d.answer(sm, protocol.SessionSnapshot{ID: "se-3", WorkspaceID: "ws-1"}, "")
		var req protocol.SendSessionMessageRequest
		sm = d.next(t, &req)
		sent(t, req, "se-3")
		d.answer(sm, protocol.SessionSnapshot{}, "the session is closed")
		q.drainUntil(t, "the attachment to come back", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
	})

	t.Run("nothing to send", func(t *testing.T) {
		s, d, _ := newPromptTestState(t)
		s.SplitSessionID.Set("se-2")
		s.SplitPane.Set(PaneSessionChat)
		s.SendPrompt(" ")
		s.SendSplitPrompt(" ")
		select {
		case sm := <-d.requests:
			t.Fatalf("sent %s", sm.Type)
		case <-time.After(50 * time.Millisecond):
		}
	})
}
