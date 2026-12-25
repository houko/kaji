//go:build !js

package server_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func connectTestClient(t *testing.T, ctx context.Context, d *server.Daemon, handlers client.EventHandlers) *client.Client {
	t.Helper()
	cl := client.New(client.Options{URL: d.WSURL()}, handlers)
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl
}

func countUserRows(t *testing.T, ctx context.Context, cl *client.Client, sessionID string) int {
	t.Helper()
	tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, row := range tl.Rows {
		if row.Item.Type == protocol.TimelineUserMessage {
			n++
		}
	}
	return n
}

func TestKeyedWorkspaceCreationIsIdempotentAcrossRestart(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var mu sync.Mutex
	var phases []protocol.CreationPhase
	cl := connectTestClient(t, ctx, d, client.EventHandlers{
		OnCreationUpdate: func(s protocol.CreationSnapshot) {
			mu.Lock()
			phases = append(phases, s.Phase)
			mu.Unlock()
		},
	})
	req := protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Keyed demo",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Summarize the demo files",
		IdempotencyKey: "ws-key-1",
		Subscribe:      true,
	}
	nameless := protocol.CreateWorkspaceRequest{Cwd: dir, InitialSession: &protocol.SessionConfig{Title: "No provider"}, InitialPrompt: "hi"}
	if _, err := cl.CreateWorkspace(ctx, nameless); err == nil || !strings.Contains(err.Error(), "no provider given") {
		t.Fatalf("a workspace whose session names no provider: %v", err)
	}
	first, err := cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Session == nil || first.Creation == nil || first.Creation.Phase != protocol.CreationCompleted {
		t.Fatalf("unexpected first response: %+v", first)
	}
	mu.Lock()
	got := append([]protocol.CreationPhase(nil), phases...)
	mu.Unlock()
	want := []protocol.CreationPhase{protocol.CreationAccepted, protocol.CreationWorkspaceReady, protocol.CreationSessionReady, protocol.CreationPromptStarted, protocol.CreationCompleted}
	if strings.Join(phaseStrings(got), ",") != strings.Join(phaseStrings(want), ",") {
		t.Fatalf("progress phases = %v, want %v", got, want)
	}

	// The retry a client sends after a dropped socket replays the result.
	again, err := cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if again.Workspace.ID != first.Workspace.ID || again.Session == nil || again.Session.ID != first.Session.ID {
		t.Fatalf("retry created new resources: %s/%v vs %s/%s", again.Workspace.ID, again.Session, first.Workspace.ID, first.Session.ID)
	}

	conflict := req
	conflict.Title = "Other title"
	if _, err := cl.CreateWorkspace(ctx, conflict); err == nil || !strings.Contains(err.Error(), "workspace_request_key_conflict") {
		t.Fatalf("expected key conflict, got %v", err)
	}

	sub, err := cl.SubscribeCreation(ctx, protocol.CreationKindWorkspace, "ws-key-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if sub == nil || sub.Phase != protocol.CreationCompleted || sub.WorkspaceID != first.Workspace.ID {
		t.Fatalf("subscribe snapshot = %+v", sub)
	}
	if missing, err := cl.SubscribeCreation(ctx, protocol.CreationKindWorkspace, "never-sent", true); err != nil || missing != nil {
		t.Fatalf("unknown key should yield nil snapshot, got %+v / %v", missing, err)
	}
	if _, err := cl.WaitForFinish(ctx, first.Session.ID, 10000); err != nil {
		t.Fatal(err)
	}
	cl.Close()
	d.Close()

	// Receipts survive a daemon restart.
	d2, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	cl2 := connectTestClient(t, ctx, d2, client.EventHandlers{})
	afterRestart, err := cl2.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if afterRestart.Workspace.ID != first.Workspace.ID {
		t.Fatalf("restart replay created a new workspace %s", afterRestart.Workspace.ID)
	}
	list, err := cl2.ListWorkspaces(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("expected one workspace, got %d", len(list))
	}
	sessions, err := cl2.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected one session, got %d", len(sessions))
	}
	if n := countUserRows(t, ctx, cl2, first.Session.ID); n != 1 {
		t.Fatalf("initial prompt delivered %d times", n)
	}
}

func TestKeyedSessionCreationAndClientMessageID(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})

	req := protocol.CreateSessionRequest{
		Cwd:            t.TempDir(),
		Config:         protocol.SessionConfig{Provider: "demo"},
		Prompt:         "Summarize the repository layout",
		IdempotencyKey: "session-key-1",
	}
	first, err := cl.CreateSession(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Title != "Summarize the repository layout" {
		t.Fatalf("title should derive from the prompt, got %q", first.Title)
	}
	second, err := cl.CreateSession(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("retry created a second session: %s vs %s", second.ID, first.ID)
	}
	if _, err := cl.WaitForFinish(ctx, first.ID, 10000); err != nil {
		t.Fatal(err)
	}

	msg := protocol.SendSessionMessageRequest{SessionID: first.ID, Text: "Now list the tests", ClientMessageID: "cm-42"}
	if _, err := cl.SendMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, msg); err != nil {
		t.Fatalf("retried send: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, first.ID, 10000); err != nil {
		t.Fatal(err)
	}
	if n := countUserRows(t, ctx, cl, first.ID); n != 2 {
		t.Fatalf("expected the prompt plus one follow-up, got %d user rows", n)
	}
	msg.Text = "Different text"
	if _, err := cl.SendMessage(ctx, msg); err == nil || !strings.Contains(err.Error(), "session_request_key_conflict") {
		t.Fatalf("expected key conflict, got %v", err)
	}
	sessions, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected one session, got %d", len(sessions))
	}
}

func phaseStrings(ps []protocol.CreationPhase) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return out
}

func TestClientReportsConnectionLostForResend(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})
	// A permission prompt keeps the turn running, so the wait is still pending when the daemon goes away.
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := cl.WaitForFinish(ctx, ag.ID, 15000)
		errCh <- err
	}()
	time.Sleep(200 * time.Millisecond)
	d.Close()
	select {
	case err := <-errCh:
		if !errors.Is(err, client.ErrConnectionLost) {
			t.Fatalf("expected ErrConnectionLost, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("pending call never failed after the daemon closed")
	}
}
