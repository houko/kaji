package state

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func TestStopSaysWhenItDoesNotGoThrough(t *testing.T) {
	stops := map[string]func(*AppState){
		"active session": (*AppState).StopActiveSession,
		"bot":            func(s *AppState) { s.Bots.StopSession("se-1") },
		"side chat":      func(s *AppState) { s.StopSideChat("se-1") },
	}
	for name, stop := range stops {
		t.Run(name, func(t *testing.T) {
			var s *AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = &AppState{Scope: cx, Toasts: ui.NewToaster(cx), SelectedSessionID: core.NewSignal(cx, "se-1")}
				s.Bots = &BotsState{app: s}
				return ui.Toasts{Toaster: s.Toasts}
			}, nsgotest.Size(800, 600))
			stop(s)
			app.WaitFor("text:"+locales.DaemonNotConnected(s.Scope), 5*time.Second)

			d := &promptDaemon{toClient: make(chan []byte, 16), requests: make(chan protocol.SessionMessage, 16), done: make(chan struct{})}
			cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return d, nil }}, client.EventHandlers{})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := cl.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			defer cl.Close()
			s.client = cl
			stop(s)
			var req struct {
				SessionID string `json:"sessionId"`
			}
			sent := d.next(t, &req)
			if sent.Type != protocol.MsgAbortSessionReq || req.SessionID != "se-1" {
				t.Fatalf("sent %s for %q", sent.Type, req.SessionID)
			}
			d.answer(sent, protocol.SessionSnapshot{}, "session is gone")
			app.WaitFor("text:session is gone", 5*time.Second)
		})
	}
}
