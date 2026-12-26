//go:build !js

package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTitleProvenanceAndRegenerate(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.providers.Register(metadataFakeProvider{})
	// Manual mode keeps the test from reaching any real CLI installed on the host.
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.MetadataGeneration.Providers = []protocol.MetadataGenerationProvider{{Provider: "fakemeta"}}
	}); err != nil {
		t.Fatal(err)
	}
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	dir := t.TempDir()
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		InitialPrompt:  "Please add a greeting helper to the demo app",
		InitialSession: &protocol.SessionConfig{Provider: "fakemeta"},
	})
	if err != nil || resp.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if resp.Workspace.TitleSource != protocol.TitleSourceAuto || resp.Session.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("new titles are not Kaji's: workspace %q, session %q", resp.Workspace.TitleSource, resp.Session.TitleSource)
	}
	wsID, sessionID := resp.Workspace.ID, resp.Session.ID
	waitUntil := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	// The first turn titles the session; trailing punctuation is dropped.
	waitUntil("the generated session title", func() bool {
		ag, _ := d.sessions.Get(sessionID)
		return ag.Title == "Greeting helper for the demo app" && ag.TitleSource == protocol.TitleSourceAuto
	})
	waitUntil("the generated workspace title", func() bool {
		ws, _, _ := d.store.GetWorkspace(wsID)
		return ws.Title == "Add greeting helper"
	})

	// A rename is the user's; regenerate refuses it until forced, and never touches the branch.
	ws, err := cl.RenameWorkspace(ctx, wsID, "My greeting work")
	if err != nil || ws.TitleSource != protocol.TitleSourceUser {
		t.Fatalf("rename = %+v, %v", ws, err)
	}
	if _, err := cl.RegenerateWorkspaceTitle(ctx, wsID, false); err == nil || !strings.Contains(err.Error(), "set by the user") {
		t.Fatalf("regenerate a user title without force = %v", err)
	}
	ws, err = cl.RegenerateWorkspaceTitle(ctx, wsID, true)
	if err != nil || ws.Title != "Add greeting helper" || ws.TitleSource != protocol.TitleSourceAuto || ws.Branch != resp.Workspace.Branch {
		t.Fatalf("forced regenerate = %+v, %v", ws, err)
	}

	// Clearing the title goes back to the directory name, which Kaji owns.
	ws, err = cl.RenameWorkspace(ctx, wsID, "  ")
	if err != nil || ws.Title != protocol.WorkspacePlaceholderTitle(ws.Branch, dir) || ws.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("cleared title = %+v, %v", ws, err)
	}

	// Sessions follow the same rules through update_session and the regenerate RPC.
	ag, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: sessionID, Title: "Greeter"})
	if err != nil || ag.TitleSource != protocol.TitleSourceUser {
		t.Fatalf("rename session = %+v, %v", ag, err)
	}
	if _, err := cl.RegenerateSessionTitle(ctx, sessionID, false); err == nil || !strings.Contains(err.Error(), "set by the user") {
		t.Fatalf("regenerate a user session title without force = %v", err)
	}
	ag, err = cl.RegenerateSessionTitle(ctx, sessionID, true)
	if err != nil || ag.Title != "Greeting helper for the demo app" || ag.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("forced session regenerate = %+v, %v", ag, err)
	}

	// With titles that follow, a few turns about other work give the session a new one.
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.MetadataGeneration.TitlesFollow = true }); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"now a farewell", "in French too", "and its test", "run it"} {
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil("the title of the new work", func() bool {
		ag, _ := d.sessions.Get(sessionID)
		return ag.Title == "Farewell helper for the demo app" && ag.TitleSource == protocol.TitleSourceAuto
	})
}
