//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/bots"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMCPBotToolsEndToEnd(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	bs := bots.NewService(bots.Deps{
		HomeDir:  home,
		Store:    st,
		Sessions: am,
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

	homeSession, err := am.Create(protocol.CreateSessionRequest{
		Cwd: b1.Dir,
		Config: protocol.SessionConfig{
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
	ss, err := srv.SessionServer(homeSession.ID).Connect(ctx, stT, nil)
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

	// 2. bot_read_memory (defaults botId to calling session's kaji.bot_id)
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

	if r := call("bot_ask_owner", map[string]any{"itemId": items[0].ID, "title": "Choose", "question": "Continue testing?", "suggestedReplies": []string{"Yes", "No"}}); r.IsError {
		t.Fatal(textOf(r))
	}
	decisions, err := bs.ListItems(protocol.BotItemListRequest{BotID: b1.ID, Status: protocol.BotItemNeedsYou})
	if err != nil || len(decisions) != 2 {
		t.Fatalf("decisions = %+v, err=%v", decisions, err)
	}
	for _, decision := range decisions {
		if decision.AssigneeType != "bot" || decision.AssigneeID != b1.ID {
			t.Fatalf("decision cannot wake its bot: %+v", decision)
		}
		if decision.ID == items[0].ID && (decision.Number != items[0].Number || decision.Title != items[0].Title || decision.WaitReason != "Continue testing?" || len(decision.Comments) == 0 || decision.Comments[0].Body != "Triggered CI run") {
			t.Fatalf("lost work on decision: %+v", decision)
		}
	}
	if r := call("bot_ask_owner", map[string]any{"itemId": "missing", "title": "Missing", "question": "Create?"}); !r.IsError {
		t.Fatal("created a phantom item")
	}

	foreign, err := bs.UpsertItem(protocol.BotItem{BotID: b2.ID, Title: "Private QA review"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"bot_list_items", "bot_update_item", "bot_ask_owner"} {
		args := map[string]any{"itemId": foreign.ID}
		if tool == "bot_ask_owner" {
			args["title"], args["question"], args["botId"] = "Change", "Proceed?", b2.ID
		}
		if r := call(tool, args); !r.IsError {
			t.Fatalf("%s accessed another bot's item", tool)
		}
	}
	if r := call("bot_list_items", map[string]any{}); r.IsError || strings.Contains(textOf(r), foreign.ID) || !strings.Contains(textOf(r), items[0].ID) {
		t.Fatalf("open work = %s", textOf(r))
	}
	if r := call("bot_update_item", map[string]any{"itemId": items[0].ID, "status": "closed", "comment": "Verified CI"}); r.IsError {
		t.Fatal(textOf(r))
	}
	if r := call("bot_list_items", map[string]any{"status": "closed"}); r.IsError || !strings.Contains(textOf(r), items[0].ID) || strings.Contains(textOf(r), "Continue testing?") {
		t.Fatalf("closed work = %s", textOf(r))
	}
	if r := call("bot_list_items", map[string]any{"itemId": items[0].ID}); r.IsError || !strings.Contains(textOf(r), "Verified CI") || !strings.Contains(textOf(r), "Triggered CI run") {
		t.Fatalf("decision history = %s", textOf(r))
	}
	if r := call("bot_spawn_worker", map[string]any{"itemId": foreign.ID, "title": "Review", "prompt": "Check release"}); !r.IsError {
		t.Fatal("linked worker to another bot's private item")
	}

	// 5. bot_spawn_worker
	if r := call("bot_spawn_worker", map[string]any{"title": "Fix release script", "prompt": "Check release.sh flags"}); r.IsError || !strings.Contains(textOf(r), "session") {
		t.Fatalf("bot_spawn_worker failed: %s", textOf(r))
	}

	// 6. bot_post_group_message
	if r := call("bot_post_group_message", map[string]any{"groupId": grp.ID, "content": "Hey @qa-bot please run regression"}); r.IsError || !strings.Contains(textOf(r), "qa-bot") {
		t.Fatalf("bot_post_group_message failed: %s", textOf(r))
	}

	// 7. Read-only look_around role cannot see mutating bot tools
	laSession, err := am.Create(protocol.CreateSessionRequest{
		Cwd: b1.Dir,
		Config: protocol.SessionConfig{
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
	laNames := srv.ToolNames(laSession.ID)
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

func TestMCPPrimaryBotOrchestrationTools(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	var primaryID string
	bs := bots.NewService(bots.Deps{
		HomeDir:  home,
		Store:    st,
		Sessions: am,
		Config: func() protocol.DaemonConfig {
			return protocol.DaemonConfig{
				Bots: protocol.BotsConfig{PrimaryBotID: primaryID},
			}
		},
		SetPrimaryBotID: func(botID string) error {
			primaryID = botID
			return nil
		},
	})

	chief, err := bs.CreateBot(protocol.BotCreateRequest{
		Name:           "Chief",
		Handle:         "chief",
		Purpose:        "Global coordinator",
		Provider:       "demo",
		PermissionMode: protocol.BotPermAuto,
		IsPrimary:      true,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Bots: bs})

	chiefSession, err := am.Create(protocol.CreateSessionRequest{
		Cwd: chief.Dir,
		Config: protocol.SessionConfig{
			Provider: "demo",
			Labels: map[string]string{
				"kaji.bot_id":         chief.ID,
				"kaji.bot_handle":     chief.Handle,
				"kaji.bot_role":       "home",
				"kaji.bot_is_primary": "true",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stT, ctT := sdkmcp.NewInMemoryTransports()
	ss, err := srv.SessionServer(chiefSession.ID).Connect(ctx, stT, nil)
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

	// 1. bot_create inherits provider and clamps full permission escalation from non-full caller.
	revRes := call("bot_create", map[string]any{
		"name":           "Code Reviewer",
		"handle":         "reviewer",
		"purpose":        "Review Go changes",
		"permissionMode": "full",
	})
	if revRes.IsError {
		t.Fatalf("bot_create(reviewer) failed: %s", textOf(revRes))
	}
	var revBot protocol.Bot
	if err := json.Unmarshal([]byte(textOf(revRes)), &revBot); err != nil {
		t.Fatalf("unmarshal reviewer: %v", err)
	}
	if revBot.Provider != "demo" {
		t.Fatalf("expected inherited provider demo, got %q", revBot.Provider)
	}
	if revBot.PermissionMode != protocol.BotPermAuto {
		t.Fatalf("expected non-full caller escalation to clamp to auto, got %q", revBot.PermissionMode)
	}

	secRes := call("bot_create", map[string]any{
		"name":    "Security Auditor",
		"handle":  "security",
		"purpose": "Audit auth and signatures",
	})
	if secRes.IsError {
		t.Fatalf("bot_create(security) failed: %s", textOf(secRes))
	}

	// 2. bot_group_create creates group with members + includeSelf and kicks off specialists immediately.
	grpRes := call("bot_group_create", map[string]any{
		"name":           "Release Review Room",
		"description":    "Pre-release architecture & security review",
		"members":        []string{"@reviewer", "@security"},
		"includeSelf":    true,
		"routingMode":    "all",
		"initialMessage": "Please review our webhook signature rollout.",
	})
	if grpRes.IsError {
		t.Fatalf("bot_group_create failed: %s", textOf(grpRes))
	}
	var grpOut struct {
		Group   protocol.BotGroup              `json:"group"`
		Kickoff *protocol.BotGroupSendResponse `json:"kickoff"`
	}
	if err := json.Unmarshal([]byte(textOf(grpRes)), &grpOut); err != nil {
		t.Fatalf("unmarshal bot_group_create: %v (%s)", err, textOf(grpRes))
	}
	if len(grpOut.Group.MemberBotIDs) != 3 {
		t.Fatalf("expected 3 members (reviewer, security, chief), got %v", grpOut.Group.MemberBotIDs)
	}
	if grpOut.Kickoff == nil || len(grpOut.Kickoff.WokenBots) != 2 {
		t.Fatalf("expected kickoff to wake 2 specialists (excluding chief), got %+v", grpOut.Kickoff)
	}
	for _, h := range grpOut.Kickoff.WokenBots {
		if h == chief.Handle {
			t.Fatalf("kickoff must not wake calling bot @chief: %v", grpOut.Kickoff.WokenBots)
		}
	}

	// Verify bot_group_list returns the newly created group.
	if r := call("bot_group_list", map[string]any{}); r.IsError || !strings.Contains(textOf(r), "Release Review Room") {
		t.Fatalf("bot_group_list failed: %s", textOf(r))
	}

	// Wait for both specialists' replies to be auto-captured into the group transcript.
	deadline := time.Now().Add(15 * time.Second)
	var botReplies int
	for time.Now().Before(deadline) {
		msgs, err := bs.ListGroupMessages(grpOut.Group.ID, 50)
		if err == nil {
			botReplies = 0
			for _, m := range msgs {
				if m.SenderType == "bot" && m.SenderID != chief.ID {
					botReplies++
				}
			}
			if botReplies >= 2 {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if botReplies < 2 {
		t.Fatalf("expected >= 2 specialist auto-captured replies in group, got %d", botReplies)
	}

	// 3. bot_message_bot with wait=true returns specialist reply, and blocks self-messaging.
	msgRes := call("bot_message_bot", map[string]any{
		"botId":  "@reviewer",
		"prompt": "Confirm you are online.",
		"wait":   true,
	})
	if msgRes.IsError {
		t.Fatalf("bot_message_bot failed: %s", textOf(msgRes))
	}
	var msgOut struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal([]byte(textOf(msgRes)), &msgOut); err != nil || strings.TrimSpace(msgOut.Reply) == "" {
		t.Fatalf("expected non-empty reply from bot_message_bot(wait=true), got %s (err=%v)", textOf(msgRes), err)
	}
	if selfRes := call("bot_message_bot", map[string]any{"botId": "@chief", "prompt": "hi"}); !selfRes.IsError {
		t.Fatalf("expected bot_message_bot to reject self-messaging, got %s", textOf(selfRes))
	}

	// 4. Read-only look_around role receives bot_group_list but NOT mutating orchestration tools.
	laSession, err := am.Create(protocol.CreateSessionRequest{
		Cwd: chief.Dir,
		Config: protocol.SessionConfig{
			Provider: "demo",
			Labels: map[string]string{
				"kaji.bot_id":     chief.ID,
				"kaji.bot_handle": chief.Handle,
				"kaji.bot_role":   "look_around",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	laNames := srv.ToolNames(laSession.ID)
	hasGroupList := false
	for _, got := range laNames {
		if got == "bot_group_list" {
			hasGroupList = true
		}
		if got == "bot_create" || got == "bot_group_create" || got == "bot_message_bot" {
			t.Fatalf("look_around role must not receive mutating orchestration tool %s", got)
		}
	}
	if !hasGroupList {
		t.Fatalf("look_around role should receive read-only bot_group_list, got %v", laNames)
	}
}

func TestBotCreateNeverExceedsTheCallersPermission(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	bs := bots.NewService(bots.Deps{HomeDir: t.TempDir(), Store: st, Sessions: am, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{} }})
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{Bots: bs})
	for _, tc := range []struct{ caller, asked, want protocol.BotPermissionMode }{
		{protocol.BotPermAsk, protocol.BotPermAuto, protocol.BotPermAsk},
		{protocol.BotPermAsk, protocol.BotPermAcceptEdits, protocol.BotPermAsk},
		{protocol.BotPermAcceptEdits, protocol.BotPermAuto, protocol.BotPermAcceptEdits},
		{protocol.BotPermAuto, protocol.BotPermFull, protocol.BotPermAuto},
		{protocol.BotPermAuto, protocol.BotPermAsk, protocol.BotPermAsk},
		{protocol.BotPermFull, protocol.BotPermFull, protocol.BotPermFull},
	} {
		t.Run(string(tc.caller)+" asks for "+string(tc.asked), func(t *testing.T) {
			caller, err := bs.CreateBot(protocol.BotCreateRequest{Name: "Caller", Provider: "demo", PermissionMode: tc.caller})
			if err != nil {
				t.Fatal(err)
			}
			sess, err := am.Create(protocol.CreateSessionRequest{Cwd: caller.Dir, Config: protocol.SessionConfig{Provider: "demo", Labels: map[string]string{"kaji.bot_id": caller.ID, "kaji.bot_role": "home"}}})
			if err != nil {
				t.Fatal(err)
			}
			serverSide, clientSide := sdkmcp.NewInMemoryTransports()
			if _, err := srv.SessionServer(sess.ID).Connect(t.Context(), serverSide, nil); err != nil {
				t.Fatal(err)
			}
			cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			var created protocol.Bot
			call(t, cs, "bot_create", map[string]any{"name": "Helper", "permissionMode": string(tc.asked)}, &created)
			if created.PermissionMode != tc.want {
				t.Fatalf("permission = %q, want %q", created.PermissionMode, tc.want)
			}
		})
	}
}
