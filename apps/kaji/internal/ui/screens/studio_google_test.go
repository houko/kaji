//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeGoogleDaemonState struct {
	mu          sync.Mutex
	features    protocol.ServerFeatures
	status      protocol.GoogleWorkStatusResponse
	statusCalls atomic.Int32
}

func startFakeGoogleDaemon(t *testing.T, st *fakeGoogleDaemonState) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		sendEnv := func(env protocol.Envelope) {
			b, _ := json.Marshal(env)
			_ = conn.Write(ctx, websocket.MessageText, b)
		}
		sendReply := func(respType, reqID string, data any, code, errMsg string) {
			sm := protocol.SessionMessage{Type: respType, RequestID: reqID, Code: code, Error: errMsg}
			if errMsg != "" {
				sm.Type = protocol.MsgRPCError
			}
			if data != nil {
				sm.Data, _ = protocol.MarshalSessionPayload(data)
			}
			raw, _ := json.Marshal(sm)
			sendEnv(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: raw})
		}
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var env protocol.Envelope
			if json.Unmarshal(raw, &env) != nil {
				continue
			}
			switch env.Type {
			case protocol.EnvelopeHello:
				st.mu.Lock()
				feats := st.features
				st.mu.Unlock()
				info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake-google", Features: feats})
				sendEnv(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
			case protocol.EnvelopePing:
				sendEnv(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
			case protocol.EnvelopeSession:
				var sm protocol.SessionMessage
				if json.Unmarshal(env.Payload, &sm) != nil {
					continue
				}
				switch sm.Type {
				case protocol.MsgGoogleWorkStatusReq:
					st.statusCalls.Add(1)
					st.mu.Lock()
					resp := st.status
					st.mu.Unlock()
					sendReply(protocol.MsgGoogleWorkStatusResp, sm.RequestID, resp, "", "")
				default:
					sendReply(strings.TrimSuffix(sm.Type, ".request")+".response", sm.RequestID, map[string]any{}, "", "")
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

func TestStudioGoogleCapabilityAndConnGenRefresh(t *testing.T) {
	// 1. Daemon without Features.GoogleWork shows unavailable state and fires 0 googlework.status RPCs.
	legacy := &fakeGoogleDaemonState{features: protocol.ServerFeatures{GoogleWork: false}}
	legacyURL := startFakeGoogleDaemon(t, legacy)

	modern := &fakeGoogleDaemonState{
		features: protocol.ServerFeatures{GoogleWork: true},
		status: protocol.GoogleWorkStatusResponse{
			Connected: true,
			Email:     "ceo@example.org",
			Access:    protocol.GoogleWorkAccess{Files: true},
		},
	}
	modernURL := startFakeGoogleDaemon(t, modern)

	var appState *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetSubtreeAppearance(core.AppearanceDark)
		cx.SetTheme(theme.CampusTheme(""))
		appState = state.NewAppState(cx, state.BootOptions{DaemonURL: legacyURL, SkipFirstRun: true})
		return core.View{
			Style:    core.Style{FlexGrow: 1, Padding: core.All(18), Background: core.RGB(0x13263d)},
			Children: []core.Node{googleWorkspace(cx, appState, func() {})},
		}
	}, nsgotest.Size(540, 460), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitFor("id:google-unsupported", 5*time.Second)
	if got := legacy.statusCalls.Load(); got != 0 {
		t.Fatalf("expected 0 googlework.status RPCs against unsupported daemon, got %d", got)
	}

	// 2. Switching to a capable daemon triggers GoogleWorkStatus immediately and shows the account.
	appState.ConnectHost(state.HostEntry{ID: "local", Name: "Local", URL: modernURL, IsLocal: true})
	app.WaitFor("text:ceo@example.org", 5*time.Second)
	before := modern.statusCalls.Load()
	if before < 1 {
		t.Fatal("expected googlework.status RPC after connecting to capable daemon")
	}

	// 3. A fast hot-swap (ConnGen bump while ConnStatus stays "connected") re-queries GoogleWorkStatus immediately.
	modern.mu.Lock()
	modern.status = protocol.GoogleWorkStatusResponse{
		Connected: true,
		Email:     "ops@example.org",
		Access:    protocol.GoogleWorkAccess{Files: true, Mail: true},
	}
	modern.mu.Unlock()
	appState.Scope.Post(func() {
		appState.ConnGen.Set(appState.ConnGen.GetUntracked() + 1)
	})
	app.WaitFor("text:ops@example.org", 5*time.Second)
	if modern.statusCalls.Load() <= before {
		t.Fatalf("expected GoogleWorkStatus re-query on ConnGen bump: before=%d after=%d", before, modern.statusCalls.Load())
	}
}
