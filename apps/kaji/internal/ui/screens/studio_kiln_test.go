//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	studioassets "github.com/yldm-ai/kaji-assets/runtime/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeKilnDaemonState struct {
	mu            sync.Mutex
	features      protocol.ServerFeatures
	kilnAvailable bool
	// holdFirst keeps the answer to the first question back until it is closed.
	holdFirst   chan struct{}
	statusCalls atomic.Int32
}

func startFakeKilnDaemon(t *testing.T) string {
	t.Helper()
	st := &fakeKilnDaemonState{features: protocol.ServerFeatures{Kiln: true}}
	return startFakeKilnDaemonWithState(t, st)
}

func startFakeKilnDaemonWithState(t *testing.T, st *fakeKilnDaemonState) string {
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
				info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake-kiln", Features: feats})
				sendEnv(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
			case protocol.EnvelopePing:
				sendEnv(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
			case protocol.EnvelopeSession:
				var sm protocol.SessionMessage
				if json.Unmarshal(env.Payload, &sm) != nil {
					continue
				}
				switch sm.Type {
				case protocol.MsgKilnStatusReq:
					first := st.statusCalls.Add(1) == 1
					st.mu.Lock()
					avail := st.kilnAvailable
					st.mu.Unlock()
					answer := func() {
						sendReply(protocol.MsgKilnStatusResp, sm.RequestID, protocol.KilnStatusResponse{KilnAvailable: avail}, "", "")
					}
					if first && st.holdFirst != nil {
						go func() {
							<-st.holdFirst
							answer()
						}()
						continue
					}
					answer()
				case protocol.MsgKilnReadModelReq:
					var req protocol.KilnReadModelRequest
					_ = json.Unmarshal(sm.Data, &req)
					info, err := os.Stat(req.Path)
					if err != nil {
						sendReply(protocol.MsgKilnReadModelResp, sm.RequestID, nil, "", err.Error())
						continue
					}
					if info.Size() > protocol.MaxKilnModelBytes {
						ke := &protocol.KilnError{Code: protocol.KilnErrModelTooLarge, Message: protocol.ErrKilnModelTooLarge.Error()}
						sendReply(protocol.MsgKilnReadModelResp, sm.RequestID, ke, ke.Code, ke.Message)
						continue
					}
					data, err := os.ReadFile(req.Path)
					if err != nil {
						sendReply(protocol.MsgKilnReadModelResp, sm.RequestID, nil, "", err.Error())
						continue
					}
					sendReply(protocol.MsgKilnReadModelResp, sm.RequestID, protocol.KilnReadModelResponse{
						Data:       data,
						TotalSize:  int64(len(data)),
						Offset:     0,
						NextOffset: int64(len(data)),
						EOF:        true,
					}, "", "")
				default:
					// Reply cleanly to background hydration RPCs fired by AppState.ConnectHost.
					sendReply(strings.TrimSuffix(sm.Type, ".request")+".response", sm.RequestID, map[string]any{}, "", "")
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

func TestGLBPanel(t *testing.T) {
	wsURL := startFakeKilnDaemon(t)
	var appState *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetSubtreeAppearance(core.AppearanceDark)
		cx.SetTheme(theme.CampusTheme(""))
		appState = state.NewAppState(cx, state.BootOptions{DaemonURL: wsURL, SkipFirstRun: true})
		panel := studioKiln(cx, appState, func() {}, func() bool { return false }, func() string { return "" }, func(string) {})
		return core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(18), Background: core.RGB(0x13263d)}, Children: []core.Node{panel()}}
	}, nsgotest.Size(540, 460), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitFor("id:kiln-open-glb", 4*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return appState.ConnStatus.Get() == "connected" && appState.ServerInfo.Get().Features.Kiln
	})
	app.Settle()
	model, err := studioassets.Files.ReadFile("models/mira.glb")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mira.glb")
	if err := os.WriteFile(path, model, 0644); err != nil {
		t.Fatal(err)
	}
	app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Path: path}} }
	app.Press("id:kiln-open-glb")
	app.WaitFor("id:model-orbit", 10*time.Second)
	app.Press("id:kiln-close-glb")
	app.WaitFor("id:kiln-brief", 3*time.Second)

	path = filepath.Join(t.TempDir(), "Large.glb")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, (128<<20)+1); err != nil {
		t.Fatal(err)
	}
	app.Press("id:kiln-open-glb")
	app.WaitFor("text:GLB files must be 128 MiB or smaller", 5*time.Second)
}

func TestStudioKilnCapabilityAndConnGenRefresh(t *testing.T) {
	// 1. Daemon without Features.Kiln shows unavailable state and never fires kiln.status.request.
	legacy := &fakeKilnDaemonState{features: protocol.ServerFeatures{Kiln: false}}
	legacyURL := startFakeKilnDaemonWithState(t, legacy)

	modern := &fakeKilnDaemonState{features: protocol.ServerFeatures{Kiln: true}, kilnAvailable: false}
	modernURL := startFakeKilnDaemonWithState(t, modern)

	var appState *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetSubtreeAppearance(core.AppearanceDark)
		cx.SetTheme(theme.CampusTheme(""))
		appState = state.NewAppState(cx, state.BootOptions{DaemonURL: legacyURL, SkipFirstRun: true})
		panel := studioKiln(cx, appState, func() {}, func() bool { return false }, func() string { return "" }, func(string) {})
		return core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(18), Background: core.RGB(0x13263d)}, Children: []core.Node{panel()}}
	}, nsgotest.Size(540, 460), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitFor("id:kiln-unsupported", 5*time.Second)
	if got := legacy.statusCalls.Load(); got != 0 {
		t.Fatalf("expected 0 kiln.status RPCs against unsupported daemon, got %d", got)
	}

	// 2. Switching/hot-swapping to a daemon with Features.Kiln=true refreshes status immediately.
	appState.ConnectHost(state.HostEntry{ID: "local", Name: "Local", URL: modernURL, IsLocal: true})
	app.WaitFor("id:kiln-open-glb", 5*time.Second)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && modern.statusCalls.Load() < 1 {
		time.Sleep(20 * time.Millisecond)
	}
	if modern.statusCalls.Load() < 1 {
		t.Fatal("expected kiln.status RPC after connecting to capable daemon")
	}

	// 3. A fast hot-swap (ConnGen bump while ConnStatus stays "connected") re-queries KilnStatus immediately.
	before := modern.statusCalls.Load()
	modern.mu.Lock()
	modern.kilnAvailable = true
	modern.mu.Unlock()
	appState.Scope.Post(func() {
		appState.ConnGen.Set(appState.ConnGen.GetUntracked() + 1)
	})
	app.WaitFor("id:kiln-arcade", 5*time.Second)
	if modern.statusCalls.Load() <= before {
		t.Fatalf("expected KilnStatus re-query on ConnGen bump: before=%d after=%d", before, modern.statusCalls.Load())
	}
}

func TestStudioKilnKeepsTheNewestAnswer(t *testing.T) {
	daemon := &fakeKilnDaemonState{features: protocol.ServerFeatures{Kiln: true}, holdFirst: make(chan struct{})}
	url := startFakeKilnDaemonWithState(t, daemon)
	var appState *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		appState = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{studioKiln(cx, appState, func() {}, func() bool { return false }, func() string { return "" }, func(string) {})()}}
	}, nsgotest.Size(540, 460), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitUntil(5*time.Second, func() bool { return daemon.statusCalls.Load() >= 1 })
	daemon.mu.Lock()
	daemon.kilnAvailable = true
	daemon.mu.Unlock()
	appState.Scope.Post(func() { appState.ConnGen.Set(appState.ConnGen.GetUntracked() + 1) })
	app.WaitFor("id:kiln-arcade", 5*time.Second)

	close(daemon.holdFirst)
	time.Sleep(200 * time.Millisecond)
	app.Settle()
	app.WaitFor("id:kiln-arcade", time.Second)
}
