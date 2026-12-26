//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// lossyLink is a way to a daemon on which the messages lost reports do not arrive, as on a link too slow for them. up tells a request from an answer.
func lossyLink(t *testing.T, d *server.Daemon, lost func(up bool, sm protocol.SessionMessage) bool) (url string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		near, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer near.CloseNow()
		far, _, err := websocket.Dial(r.Context(), d.WSURL(), nil)
		if err != nil {
			return
		}
		defer far.CloseNow()
		near.SetReadLimit(-1)
		far.SetReadLimit(-1)
		ctx, cancel := context.WithCancel(r.Context())
		pass := func(dst, src *websocket.Conn, up bool) {
			defer cancel()
			for {
				typ, data, err := src.Read(ctx)
				if err != nil {
					return
				}
				var env protocol.Envelope
				var sm protocol.SessionMessage
				if json.Unmarshal(data, &env) == nil && env.Type == protocol.EnvelopeSession && json.Unmarshal(env.Payload, &sm) == nil && lost(up, sm) {
					continue
				}
				if dst.Write(ctx, typ, data) != nil {
					return
				}
			}
		}
		go pass(near, far, false)
		pass(far, near, true)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

// The workspaces that did not arrive in time are read again, and what waited for them goes out then, once.
func TestRefreshIsRepeatedUntilTheWorkspacesArrive(t *testing.T) {
	d, owner := startPairingDaemon(t)
	made, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Site", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	var reads, sends atomic.Int64
	link := lossyLink(t, d, func(up bool, sm protocol.SessionMessage) bool {
		switch {
		case up && sm.Type == protocol.MsgFetchWorkspacesReq:
			return reads.Add(1) <= 4
		case up && sm.Type == protocol.MsgSendSessionMsgReq:
			sends.Add(1)
		}
		return false
	})
	s, app := startPairingPhone(t)
	const text = "Look at the size of the build"
	app.Post(func() {
		s.directoryLimit = 300 * time.Millisecond
		s.Outbox.Enqueue("far", OutboxEntry{ID: newClientMessageID(), SessionID: made.Session.ID, Text: text})
	})
	app.Settle()
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: link})
	app.WaitUntil(10*time.Second, func() bool { return reads.Load() > 0 })
	// Refreshes that fail together are repeated together.
	var done atomic.Int64
	for range 3 {
		s.RefreshAllThen(func() { done.Add(1) })
	}
	app.WaitUntil(20*time.Second, func() bool {
		return len(s.Workspaces.GetUntracked()) == 1 && len(s.Outbox.hostEntries("far")) == 0
	})
	if done.Load() != 3 || sends.Load() != 1 {
		t.Fatalf("%d of 3 refreshes ended, and the message went out %d times", done.Load(), sends.Load())
	}
}

// One repeat waits for a connection, however many refreshes fail on it, and none once the connection is gone.
func TestOneRefreshRepeatsForAConnection(t *testing.T) {
	d, _ := startPairingDaemon(t)
	var reads atomic.Int64
	link := lossyLink(t, d, func(up bool, sm protocol.SessionMessage) bool {
		if up && sm.Type == protocol.MsgFetchWorkspacesReq {
			reads.Add(1)
			return true
		}
		return false
	})
	s, app := startPairingPhone(t)
	app.Post(func() { s.directoryLimit = 100 * time.Millisecond })
	app.Settle()
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: link})
	app.WaitUntil(10*time.Second, func() bool { return s.refreshRetry.waiting })
	app.Post(func() {
		cl, was := s.Client(), s.refreshRetry
		for range 5 {
			s.retryRefresh(cl)
		}
		if s.refreshRetry != was {
			t.Errorf("more failures changed the repeat from %+v to %+v", was, s.refreshRetry)
		}
	})
	app.WaitUntil(10*time.Second, func() bool { return reads.Load() >= 2 && s.refreshRetry.waiting })
	if got := s.refreshRetry.delay; got != 4*time.Second {
		t.Fatalf("the wait after the second failure is followed by one of %s", got)
	}
	_ = s.Client().Close()
	n := reads.Load()
	time.Sleep(2500 * time.Millisecond)
	if got := reads.Load(); got != n {
		t.Fatalf("read %d more times over a connection that is gone", got-n)
	}
}

// A message whose answer does not come in time goes out again under its ID on the same connection, before those after it, and the daemon takes it once.
func TestOutboxSendsAgainWithoutAReconnect(t *testing.T) {
	d, owner := startPairingDaemon(t)
	made, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Site", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"shown", "background"} {
		t.Run(host, func(t *testing.T) {
			var sends, answers atomic.Int64
			link := lossyLink(t, d, func(up bool, sm protocol.SessionMessage) bool {
				if up && sm.Type == protocol.MsgSendSessionMsgReq {
					sends.Add(1)
				}
				return !up && sm.Type == protocol.MsgSendSessionMsgResp && answers.Add(1) == 1
			})
			s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: link}, HostEntry{ID: "background", Name: "Laptop", URL: link})
			app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.answers("background") })
			first, second := "First to "+host, "Second to "+host
			app.Post(func() {
				s.Outbox.sendLimit, s.Outbox.retryDelay = time.Second, 100*time.Millisecond
				for _, text := range []string{first, second} {
					s.Outbox.Enqueue(host, OutboxEntry{ID: newClientMessageID(), SessionID: made.Session.ID, Text: text})
				}
			})
			app.Settle()
			app.WaitUntil(20*time.Second, func() bool { return len(s.Outbox.hostEntries(host)) == 0 })
			// On a busy machine another answer can miss the limit, so there may be more.
			if n := sends.Load(); n < 3 {
				t.Errorf("sent %d messages, want at least the first twice and the second once", n)
			}
			// The session takes the second message once it is done with the first.
			var got []string
			app.WaitUntil(30*time.Second, func() bool {
				tail, err := owner.FetchTimeline(t.Context(), protocol.FetchTimelineRequest{SessionID: made.Session.ID, Direction: protocol.TimelineDirectionTail, Limit: 100})
				if err != nil {
					t.Fatal(err)
				}
				got = nil
				for _, r := range tail.Rows {
					if r.Item.Type == protocol.TimelineUserMessage && strings.HasSuffix(r.Item.Text, " to "+host) {
						got = append(got, r.Item.Text)
					}
				}
				return len(got) >= 2
			})
			if !slices.Equal(got, []string{first, second}) {
				t.Errorf("the session got %q", got)
			}
		})
	}
}
