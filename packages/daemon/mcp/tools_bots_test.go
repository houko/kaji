//go:build !js

package mcp

import (
	"context"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm/kaji/packages/daemon/agent"
	"github.com/yldm/kaji/packages/daemon/bots"
	"github.com/yldm/kaji/packages/daemon/git"
	"github.com/yldm/kaji/packages/daemon/providers"
	"github.com/yldm/kaji/packages/daemon/store"
	"github.com/yldm/kaji/packages/protocol"
)

func TestMCPBotToolsEndToEnd(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	am, err := agent.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	bs := bots.NewService(bots.Deps{
		HomeDir: home,
		Store:   st,
		Agents:  am,
	})

	b1, err := bs.CreateBot(protocol.BotCreateRequest{
		Name:     "Release Bot",
		Handle:   "release-bot",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := bs.CreateBot(protocol.BotCreateRequest{
		Name:     "QA Bot",
		Handle:   "qa-bot",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	grp, err := bs.UpsertGroup(protocol.BotGroup{
		Name:         "Release War Room",
		MemberBotIDs: []string{b1.ID, b2.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Bots: bs})

	homeAgent, err := am.Create(protocol.CreateAgentRequest{
		Cwd: b1.Dir,
		Config: protocol.AgentConfig{
			Provider: "demo",
			Labels: map[string]string{
				"kaji.bot_id":     b1.ID,
				"kaji.bot_handle": b1.Handle,
				"kaji.bot_role":   "home",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	stT, ctT := sdkmcp.NewInMemoryTransports()
	ss, err := srv.SessionServer(homeAgent.ID).Connect(ctx, stT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cl := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := cl.Connect(ctx, ctT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	call := func(name string, args map[string]any) *sdkmcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool(%s) transport error: %v", name, err)
		}
		return res
	}
	textOf := func(res *sdkmcp.CallToolResult) string {
		if len(res.Content) == 0 {
			return ""
		}
		if tc, ok := res.Content[0].(*sdkmcp.TextContent); ok {
			return tc.Text
		}
		return ""
	}

	// 1. bot_list
	if r := call("bot_list", map[string]any{}); r.IsError || !strings.Contains(textOf(r), "release-bot") {
		t.Fatalf("bot_list failed: isErr=%v text=%s", r.IsError, textOf(r))
	}

	// 2. bot_read_memory (defaults botId to calling agent's kaji.bot_id)
	if r := call("bot_read_memory", map[string]any{}); r.IsError || !strings.Contains(textOf(r), b1.ID) {
		t.Fatalf("bot_read_memory failed: isErr=%v text=%s", r.IsError, textOf(r))
	}

	// 3. bot_write_memory refuses secret material, accepts clean memory & topics
	if r := call("bot_write_memory", map[string]any{"content": "API_KEY=sk-1234567890abcdef1234567890"}); !r.IsError {
		t.Fatalf("expected bot_write_memory to reject secret content")
	}
	if r := call("bot_write_memory", map[string]any{"content": "# Memory\n- Release on Tuesdays.\n"}); r.IsError {
		t.Fatalf("bot_write_memory failed: %s", textOf(r))
	}
	// Appending a single note must preserve existing MEMORY.md entries instead of wiping them.
	if r := call("bot_write_memory", map[string]any{"content": "Always check Go race conditions."}); r.IsError {
		t.Fatalf("bot_write_memory append failed: %s", textOf(r))
	}
	if memSnap, err := bs.GetMemory(b1.ID); err != nil || !strings.Contains(memSnap.Memory, "Release on Tuesdays.") || !strings.Contains(memSnap.Memory, "Always check Go race conditions.") {
		t.Fatalf("expected bot_write_memory to preserve prior memory and append new note, got err=%v memory=%q", err, memSnap.Memory)
	}
	if r := call("bot_write_memory", map[string]any{"topic": "deploy-rules", "content": "Always run smoke tests."}); r.IsError {
		t.Fatalf("bot_write_memory topic failed: %s", textOf(r))
	}

	// 4. bot_create_item + bot_update_item + bot_ask_owner
	if r := call("bot_create_item", map[string]any{"title": "Verify changelog", "status": "in_progress"}); r.IsError || !strings.Contains(textOf(r), "Verify changelog") {
		t.Fatalf("bot_create_item failed: %s", textOf(r))
	}
	items, _ := bs.ListItems(protocol.BotItemListRequest{BotID: b1.ID, IncludeClosed: true})
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	if r := call("bot_update_item", map[string]any{"itemId": items[0].ID, "status": "waiting", "waitReason": "Waiting on CI", "comment": "Triggered CI run"}); r.IsError || !strings.Contains(textOf(r), "Waiting on CI") {
		t.Fatalf("bot_update_item failed: %s", textOf(r))
	}
	if r := call("bot_ask_owner", map[string]any{"title": "Tag v1.4.0?", "question": "Ready to tag release?", "suggestedReplies": []string{"Tag now", "Wait"}}); r.IsError || !strings.Contains(textOf(r), "needs_you") {
		t.Fatalf("bot_ask_owner failed: %s", textOf(r))
	}

	// 5. bot_spawn_worker
	if r := call("bot_spawn_worker", map[string]any{"title": "Fix release script", "prompt": "Check release.sh flags"}); r.IsError || !strings.Contains(textOf(r), "agent") {
		t.Fatalf("bot_spawn_worker failed: %s", textOf(r))
	}

	// 6. bot_post_group_message
	if r := call("bot_post_group_message", map[string]any{"groupId": grp.ID, "content": "Hey @qa-bot please run regression"}); r.IsError || !strings.Contains(textOf(r), "qa-bot") {
		t.Fatalf("bot_post_group_message failed: %s", textOf(r))
	}

	// 7. Read-only look_around role cannot see mutating bot tools
	laAgent, err := am.Create(protocol.CreateAgentRequest{
		Cwd: b1.Dir,
		Config: protocol.AgentConfig{
			Provider: "demo",
			Labels: map[string]string{
				"kaji.bot_id":     b1.ID,
				"kaji.bot_handle": b1.Handle,
				"kaji.bot_role":   "look_around",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	laNames := srv.ToolNames(laAgent.ID)
	hasSuggest := false
	for _, got := range laNames {
		if got == "bot_suggest" {
			hasSuggest = true
		}
	}
	if !hasSuggest {
		t.Fatalf("look_around role must receive read-only bot_suggest tool, got %v", laNames)
	}
	for _, forbidden := range []string{"bot_create_item", "bot_update_item", "bot_ask_owner", "bot_write_memory", "bot_spawn_worker", "bot_post_group_message"} {
		for _, got := range laNames {
			if got == forbidden {
				t.Fatalf("look_around role must not receive %s", forbidden)
			}
		}
	}
	// Verify bot_suggest creates and deduplicates read-only suggestions.
	if r := call("bot_suggest", map[string]any{"title": "Check failing CI workflow", "reason": "main branch build is red", "actionPrompt": "Inspect CI logs"}); r.IsError || !strings.Contains(textOf(r), `"created": true`) {
		t.Fatalf("bot_suggest failed: %s", textOf(r))
	}
	if r := call("bot_suggest", map[string]any{"title": "Check failing CI workflow", "reason": "duplicate", "actionPrompt": "Inspect CI logs"}); r.IsError || !strings.Contains(textOf(r), `"created": false`) {
		t.Fatalf("expected bot_suggest duplicate to report created=false, got: %s", textOf(r))
	}
}
