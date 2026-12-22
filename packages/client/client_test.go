//go:build !js

package client_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClientSDKFullFlow(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	streamEvents := make(chan protocol.AgentStreamEvent, 64)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnStreamEvent: func(ev protocol.AgentStreamEvent) {
			select {
			case streamEvents <- ev:
			default:
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	workDir := t.TempDir()
	// File write & read via RPC
	if err := cl.WriteFile(ctx, workDir, "README.md", "# Kaji SDK Test\n"); err != nil {
		t.Fatal(err)
	}
	readResp, err := cl.ReadFile(ctx, workDir, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	if readResp.Content != "# Kaji SDK Test\n" || readResp.Language != "markdown" {
		t.Fatalf("unexpected file read: %+v", readResp)
	}

	// Create workspace + agent + wait for finish
	wsResp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           workDir,
		Title:         "SDK Test WS",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo"},
		InitialPrompt: "Inspect README.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	if wsResp.Agent == nil {
		t.Fatal("expected initial agent")
	}

	waitRes, err := cl.WaitForFinish(ctx, wsResp.Agent.ID, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(waitRes.LastMessage, "Analysis for") {
		t.Fatalf("unexpected assistant response: %q", waitRes.LastMessage)
	}

	// Spawn a real PTY terminal and echo through binary WebSocket frames
	termInfo, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{
		WorkspaceID: wsResp.Workspace.ID,
		Cwd:         workDir,
		Title:       "Shell",
		Rows:        24,
		Cols:        80,
	})
	if err != nil {
		t.Fatal(err)
	}
	tc, err := cl.OpenTerminalConn(ctx, termInfo.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()

	if _, err := tc.Write([]byte("echo KAJI_PTY_OK\n")); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		buf := make([]byte, 4096)
		var acc strings.Builder
		for {
			n, err := tc.Read(buf)
			if n > 0 {
				acc.Write(buf[:n])
				if strings.Contains(acc.String(), "KAJI_PTY_OK") {
					done <- acc.String()
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PTY binary stream output")
	}
}

func TestClientRelayE2EEAndBinaryFileTransfer(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	local := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := local.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	inv, err := local.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOwner})
	if err != nil {
		t.Fatal(err)
	}
	cl := client.New(client.Options{
		URL:            d.RelayWSURL(),
		RelayPublicKey: d.PublicKeyBase64(),
		AuthToken:      inv.Offer.AuthToken,
	}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("E2EE relay connect failed: %v", err)
	}
	defer cl.Close()

	if cl.ServerInfo().ServerID != d.ServerID() {
		t.Fatalf("serverId mismatch over E2EE relay: got %q want %q", cl.ServerInfo().ServerID, d.ServerID())
	}

	// Test binary file upload & download (> 64 KiB to exercise Noise NK chunked records too!).
	workDir := t.TempDir()
	payload := make([]byte, 90*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	if err := cl.UploadFile(ctx, workDir, "assets/blob.bin", "application/octet-stream", payload); err != nil {
		t.Fatalf("UploadFile over E2EE relay failed: %v", err)
	}
	got, err := cl.DownloadFile(ctx, workDir, "assets/blob.bin")
	if err != nil {
		t.Fatalf("DownloadFile over E2EE relay failed: %v", err)
	}
	if len(got) != len(payload) || string(got) != string(payload) {
		t.Fatalf("downloaded bytes mismatch: got %d want %d", len(got), len(payload))
	}
}

func TestDisconnectClosesTerminalConns(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}

	disconnected := make(chan struct{}, 1)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnDisconnect: func(error) {
			select {
			case disconnected <- struct{}{}:
			default:
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		d.Close()
		t.Fatalf("connect: %v", err)
	}
	defer cl.Close()

	info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80})
	if err != nil {
		d.Close()
		t.Fatalf("create terminal: %v", err)
	}
	tc, err := cl.OpenTerminalConn(ctx, info.ID)
	if err != nil {
		d.Close()
		t.Fatalf("open terminal conn: %v", err)
	}

	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 256)
		for {
			_, rerr := tc.Read(buf)
			if rerr != nil {
				readDone <- rerr
				return
			}
		}
	}()

	// Stop the daemon without closing cl first; readLoop must close all termSlots.
	d.Close()

	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("OnDisconnect did not fire after daemon closed")
	}
	select {
	case rerr := <-readDone:
		if rerr == nil {
			t.Fatal("expected non-nil error from TerminalConn.Read after disconnect")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("TerminalConn.Read hung after daemon disconnect")
	}
}
