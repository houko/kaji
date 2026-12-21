//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func startFakeKilnDaemon(t *testing.T) string {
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
				info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ServerID: "fake-kiln"})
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
					sendReply(protocol.MsgKilnStatusResp, sm.RequestID, protocol.KilnStatusResponse{}, "", "")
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
