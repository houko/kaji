//go:build !js && !ios && !android

package state

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A daemon of an earlier protocol version is named as the side to update. The app reads its language meanwhile, which the race detector checks.
func TestDaemonOfAnEarlierProtocolIsNamedTooOld(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		var hello protocol.Envelope
		if wsjson.Read(r.Context(), ws, &hello) != nil {
			return
		}
		_ = wsjson.Write(r.Context(), ws, map[string]any{"type": protocol.EnvelopeStatus, "payload": protocol.ServerInfoPayload{Status: "server_info", ServerID: "old", Version: "0.1.0", ProtocolVersion: 1}})
		_, _, _ = ws.Read(r.Context())
	}))
	defer srv.Close()
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	app.WaitUntil(10*time.Second, func() bool {
		app.Post(func() { _ = locales.ActionClose(s.Scope) })
		return strings.Contains(s.ConnHelp.GetUntracked(), "too old")
	})
}
