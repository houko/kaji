//go:build !js

package mcp

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRunPromptQueuesBehindOwnTurn(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mock := providers.NewMockProvider()
	mock.StepDelay = 400 * time.Millisecond
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	cfg := func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "demo"} }
	lib := prompts.NewLibrary(st, git.NewService(), am, cfg)
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Prompts: lib, Config: cfg})
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-prompts", Title: "Prompts", Cwd: t.TempDir(), Kind: protocol.WorkspaceKindDirectory})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Save(protocol.SavedPrompt{Name: "follow-up", Body: "Now check {{target}}", Fields: []protocol.PromptField{{Name: "target", Required: true}}}); err != nil {
		t.Fatal(err)
	}

	ag, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "long task"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap, _ := am.Get(ag.ID)
		if snap.Status == protocol.SessionStatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session never started: %s", snap.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cs := connect(t, srv, ag.ID)
	var listed struct {
		Prompts []promptSummary `json:"prompts"`
	}
	call(t, cs, "list_prompts", nil, &listed)
	found := map[string]protocol.PromptScope{}
	for _, p := range listed.Prompts {
		found[p.Name] = p.Scope
	}
	if found["follow-up"] != protocol.PromptScopeDaemon || found["review"] != protocol.PromptScopeBuiltin {
		t.Fatalf("list_prompts = %+v", listed.Prompts)
	}

	var res struct {
		Session sessionSummary `json:"session"`
		Text    string         `json:"text"`
	}
	call(t, cs, "run_prompt", map[string]any{"name": "follow-up", "fields": map[string]string{"target": "the logs"}}, &res)
	if res.Text != "Now check the logs" || res.Session.SessionID != ag.ID || res.Session.Status != protocol.SessionStatusRunning || res.Session.QueuedMessages != 1 {
		t.Fatalf("run_prompt on itself = %+v", res)
	}
	waitSettled(t, am, ag.ID)
	rows, err := st.ListTimelinePrompts(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	for _, r := range rows {
		sent = append(sent, r.Item.Text)
	}
	if len(sent) != 2 || sent[1] != "Now check the logs" {
		t.Fatalf("user messages = %q", sent)
	}
}
