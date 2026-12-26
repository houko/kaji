//go:build !js

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startScriptedDaemon answers each request type with a fixed reply, as often as it is asked, and drops the connection right after it answered the request named last, as a daemon that crashed does.
func startScriptedDaemon(t *testing.T, last string, replies map[string]any) string {
	t.Helper()
	for _, name := range []string{"KAJI_HOST", "KAJI_HOME", "KAJI_SESSION_ID", "KAJI_WORKSPACE_ID"} {
		t.Setenv(name, "")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		send := func(typ protocol.EnvelopeType, payload any) {
			data, err := json.Marshal(payload)
			if err != nil {
				t.Error(err)
				return
			}
			frame, _ := json.Marshal(protocol.Envelope{Type: typ, Payload: data})
			_ = conn.Write(r.Context(), websocket.MessageText, frame)
		}
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			if err := json.Unmarshal(data, &env); err != nil {
				t.Error(err)
				return
			}
			switch env.Type {
			case protocol.EnvelopeHello:
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ServerID: "srv", ProtocolVersion: protocol.ProtocolVersion})
			case protocol.EnvelopeSession:
				var req protocol.SessionMessage
				if err := json.Unmarshal(env.Payload, &req); err != nil {
					t.Error(err)
					return
				}
				res := protocol.SessionMessage{Type: strings.TrimSuffix(req.Type, "request") + "response", RequestID: req.RequestID}
				if reply, ok := replies[req.Type]; ok {
					res.Data, _ = json.Marshal(reply)
				} else {
					res.Type, res.Error = protocol.MsgRPCError, "unexpected request "+req.Type
				}
				send(protocol.EnvelopeSession, res)
				if req.Type == last {
					return
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}
