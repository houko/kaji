//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSavedPromptRPCs(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	changed := make(chan struct{}, 8)
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "saved-prompts"}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgPromptsChangedEvent {
				changed <- struct{}{}
			}
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	waitChanged := func() {
		t.Helper()
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("timed out waiting for prompt.changed")
		}
	}

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".kaji", "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kaji", "prompts", "triage.md"), []byte("---\ntitle: Triage\nfields:\n  - name: ticket\n    required: true\n---\nTriage {{ticket}} in {{workspace}}.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Prompts"})
	if err != nil {
		t.Fatal(err)
	}
	wsID := res.Workspace.ID

	if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "Bad Name", Body: "x"}); err == nil {
		t.Fatal("an invalid name was saved")
	}
	saved, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "ship-trunk", Title: "My trunk ship", Body: "Ship {{branch}} my way"})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Scope != protocol.PromptScopeDaemon || !saved.ShadowsBuiltin() {
		t.Fatalf("saved = %+v", saved)
	}
	waitChanged()

	list, err := cl.ListPrompts(ctx, wsID)
	if err != nil {
		t.Fatal(err)
	}
	scopes := map[string]protocol.PromptScope{}
	for _, p := range list.Prompts {
		scopes[p.Name] = p.Scope
	}
	if scopes["triage"] != protocol.PromptScopeRepo || scopes["ship-trunk"] != protocol.PromptScopeDaemon || scopes["review"] != protocol.PromptScopeBuiltin {
		t.Fatalf("scopes = %v", scopes)
	}
	if outside, _ := cl.ListPrompts(ctx, ""); len(outside.Prompts) != len(list.Prompts)-1 {
		t.Fatalf("without a workspace %d prompts, with it %d", len(outside.Prompts), len(list.Prompts))
	}

	if _, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: "triage", WorkspaceID: wsID}); err == nil {
		t.Fatal("a render without a required field succeeded")
	}
	out, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: "triage", WorkspaceID: wsID, Fields: map[string]string{"ticket": "ENG-7"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "Triage ENG-7 in Prompts." || out.Scope != protocol.PromptScopeRepo {
		t.Fatalf("render = %+v", out)
	}

	run, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "triage", WorkspaceID: wsID, NewSession: true, Fields: map[string]string{"ticket": "ENG-8"}, Defaults: protocol.PromptRunSettings{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Created || run.Session.WorkspaceID != wsID || run.Session.Provider != "demo" || run.Session.Title != "Triage" || run.Text != "Triage ENG-8 in Prompts." {
		t.Fatalf("run = %+v", run)
	}

	if err := cl.DeletePrompt(ctx, "ship-trunk"); err != nil {
		t.Fatal(err)
	}
	waitChanged()
	if err := cl.DeletePrompt(ctx, "ship-trunk"); err == nil {
		t.Fatal("deleting the built-in prompt itself succeeded")
	}
}

func TestSavedPromptPermissions(t *testing.T) {
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	viewer := newSessionPermissions(viewerPerms)
	if !viewer.allowsInbound(protocol.MsgPromptListReq) || !viewer.allowsInbound(protocol.MsgPromptRenderReq) || !viewer.allowsOutbound(protocol.MsgPromptsChangedEvent) {
		t.Fatal("a viewer lists and renders prompts")
	}
	if viewer.allowsInbound(protocol.MsgPromptRunReq) {
		t.Fatal("a viewer cannot run a prompt")
	}
	operatorPerms, _ := protocol.PresetPermissions(protocol.PresetOperator)
	operator := newSessionPermissions(operatorPerms)
	if !operator.allowsInbound(protocol.MsgPromptRunReq) {
		t.Fatal("an operator runs prompts")
	}
	if operator.allowsInbound(protocol.MsgPromptUpsertReq) || operator.allowsInbound(protocol.MsgPromptDeleteReq) {
		t.Fatal("the host-wide library needs daemon.manage to change")
	}
	hub := newSessionPermissions([]protocol.DaemonPermission{protocol.PermHubExecute})
	if !hub.allowsInbound(protocol.MsgPromptRunReq) {
		t.Fatal("hub clients run prompts on sessions")
	}
}
