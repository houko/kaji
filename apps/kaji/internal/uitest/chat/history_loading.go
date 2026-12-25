//go:build !js

package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// slowHistory is a line to a daemon that keeps the answers to history requests back, or turns them into failures.
type slowHistory struct {
	url string
	mu  sync.Mutex
	// held is closed to let the answers through.
	held    chan struct{}
	refuses bool
}

func startSlowHistory(t *testing.T, daemonURL string) *slowHistory {
	t.Helper()
	h := &slowHistory{held: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer app.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		daemon, _, err := websocket.Dial(ctx, daemonURL, nil)
		if err != nil {
			return
		}
		defer daemon.CloseNow()
		app.SetReadLimit(-1)
		daemon.SetReadLimit(-1)
		go func() {
			defer cancel()
			for {
				kind, data, err := app.Read(ctx)
				if err != nil || daemon.Write(ctx, kind, data) != nil {
					return
				}
			}
		}()
		for {
			kind, data, err := daemon.Read(ctx)
			if err != nil {
				return
			}
			var env protocol.Envelope
			var sm protocol.SessionMessage
			if kind != websocket.MessageText || json.Unmarshal(data, &env) != nil || env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil || sm.Type != protocol.MsgFetchTimelineResp {
				if app.Write(ctx, kind, data) != nil {
					return
				}
				continue
			}
			h.mu.Lock()
			held, refuses := h.held, h.refuses
			h.mu.Unlock()
			if refuses {
				env.Payload, _ = json.Marshal(protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: sm.RequestID, Error: "history is unavailable"})
				data, _ = json.Marshal(env)
			}
			go func() {
				select {
				case <-held:
					_ = app.Write(ctx, kind, data)
				case <-ctx.Done():
				}
			}()
		}
	}))
	t.Cleanup(srv.Close)
	h.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return h
}

// answer lets what was held back through; whether later requests are refused is up to refuses.
func (h *slowHistory) answer(refuses bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refuses = refuses
	select {
	case <-h.held:
	default:
		close(h.held)
	}
}

// UnreadHistoryIsNotEmpty covers opening a conversation on a host that takes its time: a spinner stands for the history until it arrives, a failed read offers another try, and only a session known to have no history gets the empty state with its example prompts.
func UnreadHistoryIsNotEmpty(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	res := seedLongConversation(t, d, 1)
	host := startSlowHistory(t, d.WSURL())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: host.url, AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	const chat = "id:session-conversation"
	const loading = chat + " >> id:timeline-loading"
	noExamples := func(when string) {
		t.Helper()
		for _, text := range []string{"Start a conversation", "Inspect project structure"} {
			if app.Exists(chat + " >> text:" + text) {
				t.Fatalf("%s the chat says %q", when, text)
			}
		}
	}

	// 1. The history is on its way.
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor(chat, 5*time.Second)
	noExamples("before its history arrived")
	// In a real window the clock moves only as the test moves it.
	app.Advance(300 * time.Millisecond)
	app.WaitFor(loading, 3*time.Second)
	noExamples("while its history loads")
	app.Settle()
	app.Screenshot("history-loading/01-loading")
	host.answer(false)
	app.WaitFor(chat+" >> text:Follow-up 01 >> nth=0", 8*time.Second)
	app.WaitForGone(loading, 3*time.Second)

	// 2. A session nobody has written to is empty once the host said so.
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	open := func(title string) {
		t.Helper()
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: res.Workspace.ID, Cwd: res.Workspace.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		app.WaitFor("id:session-tab-"+ag.ID, 5*time.Second)
		app.Press("id:session-tab-" + ag.ID)
	}
	open("Write the notes")
	app.WaitFor(chat+" >> text:Start a conversation", 5*time.Second)

	// 3. A failed read is not an empty history either.
	host.answer(true)
	open("Check the links")
	app.WaitFor("id:timeline-sync-retry", 5*time.Second)
	noExamples("after a failed read")
	app.Settle()
	app.Screenshot("history-loading/02-failed")
	host.answer(false)
	app.Press("id:timeline-sync-retry")
	app.WaitFor(chat+" >> text:Start a conversation", 8*time.Second)
	app.WaitForGone("id:timeline-sync-status", 3*time.Second)
}
