//go:build !js

package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonWebSocketE2E(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()

	d, err := Start(Options{
		HomeDir:    home,
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, d.WSURL(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	// 1. Send hello handshake.
	hello, _ := json.Marshal(protocol.Envelope{
		Type:            protocol.EnvelopeHello,
		ClientID:        "test-client",
		ClientType:      protocol.ClientDesktop,
		ProtocolVersion: protocol.ProtocolVersion,
	})
	if err := conn.Write(ctx, websocket.MessageText, hello); err != nil {
		t.Fatal(err)
	}

	// 2. Receive status.server_info.
	_, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var env protocol.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != protocol.EnvelopeStatus {
		t.Fatalf("expected status envelope, got %q", env.Type)
	}
	var info protocol.ServerInfoPayload
	if err := json.Unmarshal(env.Payload, &info); err != nil {
		t.Fatal(err)
	}
	if info.Status != "server_info" || !info.Features.TerminalBinary {
		t.Fatalf("unexpected server_info: %+v", info)
	}

	// 3. Create workspace with initial demo agent prompt.
	reqData, _ := protocol.MarshalSessionPayload(protocol.CreateWorkspaceRequest{
		Cwd:            workDir,
		Title:          "E2E Workspace",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Summarize this workspace",
	})
	smBytes, _ := json.Marshal(protocol.SessionMessage{
		Type:      protocol.MsgCreateWorkspaceReq,
		RequestID: "req-1",
		Data:      reqData,
	})
	sendEnv, _ := json.Marshal(protocol.Envelope{
		Type:    protocol.EnvelopeSession,
		Payload: smBytes,
	})
	if err := conn.Write(ctx, websocket.MessageText, sendEnv); err != nil {
		t.Fatal(err)
	}

	// Read until we get req-1 reply.
	var created protocol.CreateWorkspaceResponse
	for {
		_, msgBytes, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var e protocol.Envelope
		if err := json.Unmarshal(msgBytes, &e); err != nil || e.Type != protocol.EnvelopeSession {
			continue
		}
		var sm protocol.SessionMessage
		if err := json.Unmarshal(e.Payload, &sm); err != nil {
			continue
		}
		if sm.RequestID == "req-1" {
			if sm.Type == protocol.MsgRPCError {
				t.Fatalf("create workspace RPC error: %s", sm.Error)
			}
			if err := json.Unmarshal(sm.Data, &created); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if created.Workspace.ID == "" || created.Session == nil {
		t.Fatalf("expected created workspace and session: %+v", created)
	}
}
