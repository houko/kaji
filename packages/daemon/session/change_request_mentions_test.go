//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestChangeRequestMentions(t *testing.T) {
	rows := []protocol.TimelineRow{
		{Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "look at https://github.com/acme/widgets/pull/1"}},
		{Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "I'll open https://github.com/acme/widgets/pull/42 after the fix, see also https://gitlab.com/acme/rocket/-/merge_requests/7."}},
		{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{
			Type: protocol.ToolDetailShell, Command: "gh pr create --fill --base main", Output: "Creating pull request for feat/x into main\n\nhttps://github.com/acme/widgets/pull/42\n",
		}}},
		{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{
			Type: protocol.ToolDetailShell, Command: "glab mr create", Output: "https://gitlab.com/acme/rocket/-/merge_requests/9",
		}}},
	}
	got := ChangeRequestMentions(rows)
	if len(got) != 2 {
		t.Fatalf("mentions = %+v", got)
	}
	if got[0].Ref.URL != "https://github.com/acme/widgets/pull/42" || !got[0].Created {
		t.Fatalf("the PR printed by gh pr create is created: %+v", got[0])
	}
	if got[1].Ref.URL != "https://gitlab.com/acme/rocket/-/merge_requests/7" || got[1].Created || got[1].Ref.Forge != "gitlab" {
		t.Fatalf("a merge request only mentioned in prose: %+v", got[1])
	}
}

func TestLastTurnChangeRequestMentions(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "demo", Mode: "default"},
		Prompt:      "Review https://github.com/acme/widgets/pull/1",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Now check https://gitlab.com/acme/rocket/-/merge_requests/7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	// The demo provider echoes the prompt in its answer; only the latest turn is scanned.
	got, err := mgr.LastTurnChangeRequestMentions(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.URL != "https://gitlab.com/acme/rocket/-/merge_requests/7" {
		t.Fatalf("last turn mentions = %+v", got)
	}
}
