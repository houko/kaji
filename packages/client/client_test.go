//go:build !js

package client_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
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

	streamEvents := make(chan protocol.SessionStreamEvent, 64)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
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

	// Create workspace + session + wait for finish
	wsResp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            workDir,
		Title:          "SDK Test WS",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Inspect README.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	if wsResp.Session == nil {
		t.Fatal("expected initial session")
	}

	waitRes, err := cl.WaitForFinish(ctx, wsResp.Session.ID, 5000)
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

func TestClientBinaryFileTransfer(t *testing.T) {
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
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// Larger than one 64 KiB frame, so the file is sent in chunks.
	workDir := t.TempDir()
	payload := make([]byte, 90*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	if err := cl.UploadFile(ctx, workDir, "assets/blob.bin", "application/octet-stream", payload); err != nil {
		t.Fatalf("UploadFile failed: %v", err)
	}
	got, err := cl.DownloadFile(ctx, workDir, "assets/blob.bin")
	if err != nil {
		t.Fatalf("DownloadFile failed: %v", err)
	}
	if len(got) != len(payload) || string(got) != string(payload) {
		t.Fatalf("downloaded bytes mismatch: got %d want %d", len(got), len(payload))
	}
	part, size, err := cl.DownloadFileRange(ctx, workDir, "assets/blob.bin", 70*1024, 300*1024)
	if err != nil || size != int64(len(payload)) || !bytes.Equal(part, payload[70*1024:]) {
		t.Fatalf("the end of the file: %d bytes of %d, %v", len(part), size, err)
	}
	if _, _, err := cl.DownloadFileRange(ctx, workDir, "assets/blob.bin", 0, protocol.MaxFileDownloadBytes+1); err == nil {
		t.Fatal("a part larger than a download was sent")
	}
}

// slowTransport reads slower than the daemon can queue, as a remote link does.
type slowTransport struct{ relay.Transport }

func (s slowTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	time.Sleep(5 * time.Millisecond)
	return s.Transport.Read(ctx)
}

func TestClientDownloadsLargestFileOverSlowLink(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	workDir := t.TempDir()
	payload := make([]byte, protocol.MaxFileDownloadBytes)
	for i := range payload {
		payload[i] = byte(i * 7 % 251)
	}
	if err := os.WriteFile(filepath.Join(workDir, "largest.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{Dialer: func(ctx context.Context) (relay.Transport, error) {
		conn, err := client.DialTransport(ctx, d.WSURL())
		return slowTransport{conn}, err
	}}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	got, err := cl.DownloadFile(ctx, workDir, "largest.bin")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %d bytes of %d, or other contents", len(got), len(payload))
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

// TestReattachTerminal lets go of a terminal and attaches to it again on the same connection: the screen is replayed, whatever the terminal wrote meanwhile, and later output still arrives.
func TestReattachTerminal(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	first, err := cl.OpenTerminalConn(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	// Far more chunks than the client keeps for a terminal that is not attached.
	if err := cl.SendTerminalInput(ctx, info.ID, "for i in $(seq 1 200); do echo away-$i; sleep 0.005; done; echo away-$((40+2))-done\r"); err != nil {
		t.Fatal(err)
	}
	for {
		out, err := cl.CaptureTerminal(ctx, info.ID)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "away-42-done") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	second, err := cl.OpenTerminalConn(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	chunks := make(chan string, 1024)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := second.Read(buf)
			if err != nil {
				close(chunks)
				return
			}
			chunks <- string(buf[:n])
		}
	}()
	var got strings.Builder
	waitFor := func(want string) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for !strings.Contains(got.String(), want) {
			select {
			case c, ok := <-chunks:
				if !ok {
					t.Fatalf("the connection ended before %q", want)
				}
				got.WriteString(c)
			case <-deadline:
				t.Fatalf("no %q in the attached terminal's output", want)
			}
		}
	}
	waitFor("away-42-done")
	if _, err := second.Write([]byte("echo back-$((40+2))\r")); err != nil {
		t.Fatal(err)
	}
	waitFor("back-42")
}
