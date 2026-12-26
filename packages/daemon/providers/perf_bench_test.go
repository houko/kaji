//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type benchSink struct{}

func (benchSink) OnReasoningDelta(string)                                                    {}
func (benchSink) OnAssistantDelta(string)                                                    {}
func (benchSink) OnToolCallStart(string, string, *protocol.ToolCallDetail)                   {}
func (benchSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {}
func (benchSink) OnTodos([]protocol.TodoItem)                                                {}
func (benchSink) OnNotice(string, string)                                                    {}
func (benchSink) OnUsage(protocol.SessionUsage)                                              {}

func BenchmarkACPUpdateStreaming(b *testing.B) {
	p := NewACPProvider(ACPProviderSpec{
		ID:      "antigravity",
		Label:   "Antigravity",
		Command: "agy",
		Args:    []string{"acp"},
		Vendor:  "antigravity",
	}, protocol.ProviderUserConf{})
	mcpNames := []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta"}

	const totalChunks = 2000
	updates := make([]json.RawMessage, 0, totalChunks+20)
	for i := 0; i < totalChunks; i++ {
		if i%4 == 0 {
			updates = append(updates, json.RawMessage(`{"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking step about the architecture and implementation details... "}}}`))
		} else {
			updates = append(updates, json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Here is a streaming response token chunk from the assistant. "}}}`))
		}
		if i%200 == 50 {
			updates = append(updates, json.RawMessage(fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call","toolCallId":"call-%d","name":"mcp_alpha_search","title":"mcp_alpha_search","kind":"read","status":"running","rawInput":{"query":"hello","toolSummary":"search"}}}`, i)))
			updates = append(updates, json.RawMessage(fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"call-%d","status":"completed","rawOutput":"found 12 matches"}}`, i)))
		}
		if i%500 == 100 {
			updates = append(updates, json.RawMessage(`{"update":{"sessionUpdate":"usage_update","used":42000,"size":200000}}`))
		}
	}

	sink := benchSink{}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var (
			lastText  strings.Builder
			seenTools = make(map[string]bool)
			toolCalls = make(map[string]*ACPToolCall)
			stateMu   sync.Mutex
			state     acpSessionState
			usage     protocol.SessionUsage
		)
		for _, raw := range updates {
			p.handleACPSessionNotification(raw, sink, &lastText, seenTools, toolCalls, mcpNames, "", &stateMu, &state, &usage, false, nil)
		}
		if lastText.Len() == 0 {
			b.Fatal("empty result")
		}
	}
}

func BenchmarkACPTerminalWrite(b *testing.B) {
	chunk := []byte("2026-12-25T11:22:27Z INFO running build step and compiling package...\n")
	b.Run("unlimited_2000chunks", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			t := &acpTerminal{running: true}
			for i := 0; i < 2000; i++ {
				_, _ = t.Write(chunk)
			}
		}
	})
	b.Run("limited_64KB_2000chunks", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			t := &acpTerminal{limit: 64 * 1024, running: true}
			for i := 0; i < 2000; i++ {
				_, _ = t.Write(chunk)
			}
		}
	})
}

func BenchmarkClaudePartialStreaming(b *testing.B) {
	startEv := map[string]any{
		"event": map[string]any{
			"type":    "message_start",
			"message": map[string]any{"id": "msg-1"},
		},
	}
	blockStartEv := map[string]any{
		"event": map[string]any{
			"type":          "content_block_start",
			"index":         float64(0),
			"content_block": map[string]any{"type": "text"},
		},
	}
	deltaEv := map[string]any{
		"event": map[string]any{
			"type":  "content_block_delta",
			"index": float64(0),
			"delta": map[string]any{"text": "streaming token chunk from claude model output "},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := &claudeSession{
			turn: &claudeTurn{sink: benchSink{}},
		}
		s.handlePartial(startEv)
		s.handlePartial(blockStartEv)
		for i := 0; i < 2000; i++ {
			s.handlePartial(deltaEv)
		}
	}
}

func BenchmarkFindACPCatalogEntry(b *testing.B) {
	ids := []string{"gemini", "vtcode", "agoragentic-acp", "nonexistent-provider"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = FindACPCatalogEntry(ids[i%len(ids)])
	}
}

func BenchmarkAntigravityMCPToolCall(b *testing.B) {
	call := ACPToolCall{
		ID:         "tc-1",
		Name:       "mcp_kaji_list_agents",
		Kind:       "read",
		Input:      map[string]any{"workspace_id": "ws-1", "toolSummary": "List agents"},
		Output:     "[]",
		MCPServers: []string{"github", "linear", "slack", "notion", "postgres", "redis", "sentry", "datadog"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = AntigravityToolCall(call, nil)
	}
}

func BenchmarkRegistrySnapshots(b *testing.B) {
	b.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	reg := NewRegistry(protocol.DaemonConfig{})
	defer reg.Close()
	ctx := context.Background()
	// Warm once so version probes are kicked off.
	_ = reg.Snapshots(ctx)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		snaps := reg.Snapshots(ctx)
		if len(snaps) == 0 {
			b.Fatal("empty snapshots")
		}
	}
}

func BenchmarkClaudeListCommands(b *testing.B) {
	cfgDir := b.TempDir()
	cwd := b.TempDir()
	cmdDir := filepath.Join(cfgDir, "commands")
	skillDir := filepath.Join(cfgDir, "skills")
	projCmdDir := filepath.Join(cwd, ".claude", "commands")
	for _, d := range []string{cmdDir, skillDir, projCmdDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		content := fmt.Sprintf("---\ndescription: Run custom command number %d for workspace tasks\nargument-hint: <target>\n---\nBody of command %d\n", i, i)
		if err := os.WriteFile(filepath.Join(cmdDir, fmt.Sprintf("cmd-%02d.md", i)), []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		sd := filepath.Join(skillDir, fmt.Sprintf("skill-%02d", i))
		if err := os.MkdirAll(sd, 0o755); err != nil {
			b.Fatal(err)
		}
		content := fmt.Sprintf("---\nname: skill-%02d\ndescription: Detailed skill description for skill %d\n---\nInstructions...\n", i, i)
		if err := os.WriteFile(filepath.Join(sd, "SKILL.md"), []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		content := fmt.Sprintf("---\ndescription: Project command %d\n---\nBody\n", i)
		if err := os.WriteFile(filepath.Join(projCmdDir, fmt.Sprintf("proj-%02d.md", i)), []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}

	c := NewClaudeProvider(protocol.ProviderUserConf{})
	launch := LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cmds, err := c.ListCommands(ctx, cwd, launch)
		if err != nil || len(cmds) != 35 {
			b.Fatalf("cmds=%d err=%v", len(cmds), err)
		}
	}
}

func BenchmarkClaudeFetchCatalog(b *testing.B) {
	cfgDir := b.TempDir()
	settings := `{"model":"claude-opus-4-6","env":{"ANTHROPIC_MODEL":"gateway/opus","ANTHROPIC_DEFAULT_SONNET_MODEL":"gateway/sonnet","ANTHROPIC_DEFAULT_HAIKU_MODEL":"gateway/haiku"}}`
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(settings), 0o644); err != nil {
		b.Fatal(err)
	}
	c := NewClaudeProvider(protocol.ProviderUserConf{})
	launch := LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cat, err := c.FetchCatalog(ctx, launch)
		if err != nil || len(cat.Models) == 0 {
			b.Fatalf("models=%d err=%v", len(cat.Models), err)
		}
	}
}

func TestClaudeCatalogAndCommandsCacheFreshness(t *testing.T) {
	cfgDir := t.TempDir()
	cmdDir := filepath.Join(cfgDir, "commands")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(cfgDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"model":"custom/model-a"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "hello.md"), []byte("---\ndescription: v1\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := NewClaudeProvider(protocol.ProviderUserConf{})
	launch := LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}}
	ctx := context.Background()

	cat, err := c.FetchCatalog(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	hasModel := func(cat ProviderCatalog, id string) bool {
		for _, m := range cat.Models {
			if m.ID == id {
				return true
			}
		}
		return false
	}
	if !hasModel(cat, "custom/model-a") {
		t.Fatalf("missing custom/model-a: %+v", cat.Models)
	}
	cmds, err := c.ListCommands(ctx, "", launch)
	if err != nil || len(cmds) != 1 || cmds[0].Description != "v1" {
		t.Fatalf("initial cmds = %+v, err = %v", cmds, err)
	}

	// Mutate settings.json and command markdown; caches must invalidate immediately.
	if err := os.WriteFile(settingsPath, []byte(`{"model":"custom/model-b-updated"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "hello.md"), []byte("---\ndescription: v2-updated\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "extra.md"), []byte("---\ndescription: extra\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cat2, err := c.FetchCatalog(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	if !hasModel(cat2, "custom/model-b-updated") || hasModel(cat2, "custom/model-a") {
		t.Fatalf("stale catalog cache: %+v", cat2.Models)
	}
	cmds2, err := c.ListCommands(ctx, "", launch)
	if err != nil || len(cmds2) != 2 || cmds2[1].Description != "v2-updated" {
		t.Fatalf("stale commands cache: %+v, err=%v", cmds2, err)
	}
}

func TestACPTerminalLimitCompactionUTF8(t *testing.T) {
	term := &acpTerminal{limit: 16, running: true}
	for i := 0; i < 50; i++ {
		_, _ = term.Write([]byte("你好a")) // 7 bytes each
	}
	got := term.outputString()
	if !term.truncated || len(got) > 16 {
		t.Fatalf("truncated=%v len=%d got=%q", term.truncated, len(got), got)
	}
	if !strings.HasSuffix(got, "你好a") {
		t.Fatalf("unexpected tail: %q", got)
	}
}

func TestFastExtractACPTextChunkParity(t *testing.T) {
	cases := []struct {
		raw      string
		wantOK   bool
		wantKind uint8
		wantText string
	}{
		{
			raw:      `{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello world"}}}`,
			wantOK:   true,
			wantKind: acpChunkMessage,
			wantText: "hello world",
		},
		{
			raw:      `{"sessionId":"s-1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"line1\nline2\t\"quoted\"\\slash\/"}}}`,
			wantOK:   true,
			wantKind: acpChunkThought,
			wantText: "line1\nline2\t\"quoted\"\\slash/",
		},
		{
			raw:    `{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"unicode \u0041"}}}`,
			wantOK: false, // \uXXXX safely falls back to encoding/json
		},
		{
			raw:    `{"update":{"sessionUpdate":"tool_call","toolCallId":"c1","content":[{"type":"text","text":"x"}]}}`,
			wantOK: false,
		},
		{
			raw:    `{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"unterminated`,
			wantOK: false,
		},
	}
	for _, tc := range cases {
		kind, text, ok := fastExtractACPTextChunk([]byte(tc.raw))
		if ok != tc.wantOK || kind != tc.wantKind || text != tc.wantText {
			t.Fatalf("raw=%s got (kind=%d, text=%q, ok=%v), want (%d, %q, %v)", tc.raw, kind, text, ok, tc.wantKind, tc.wantText, tc.wantOK)
		}
	}
}

func TestFastExtractACPUsageUpdateParity(t *testing.T) {
	cases := []struct {
		raw      string
		wantOK   bool
		wantUsed float64
		wantSize float64
	}{
		{raw: `{"update":{"sessionUpdate":"usage_update","used":42000,"size":200000}}`, wantOK: true, wantUsed: 42000, wantSize: 200000},
		{raw: `{"sessionId":"s-1","update":{"sessionUpdate":"usage_update","size":128000.5,"used":1024.25}}`, wantOK: true, wantUsed: 1024.25, wantSize: 128000.5},
		{raw: `{"update":{"sessionUpdate":"agent_message_chunk","used":1,"size":2}}`, wantOK: false},
		{raw: `{"update":{"sessionUpdate":"usage_update","used":100}}`, wantOK: false},
	}
	for _, tc := range cases {
		used, size, ok := fastExtractACPUsageUpdate([]byte(tc.raw))
		if ok != tc.wantOK || used != tc.wantUsed || size != tc.wantSize {
			t.Fatalf("raw=%s got (%v,%v,%v) want (%v,%v,%v)", tc.raw, used, size, ok, tc.wantUsed, tc.wantSize, tc.wantOK)
		}
	}
}

func TestRegistrySnapshotsCacheInvalidatesOnBinaryChange(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")

	reg := NewRegistry(protocol.DaemonConfig{})
	defer reg.Close()
	ctx := context.Background()

	find := func(snaps []protocol.ProviderSnapshotEntry, id string) protocol.ProviderSnapshotEntry {
		for _, s := range snaps {
			if s.Provider == id {
				return s
			}
		}
		return protocol.ProviderSnapshotEntry{}
	}

	// Prime cache without claude binary.
	if s := find(reg.Snapshots(ctx), "claude"); s.Status == protocol.ProviderStatusReady {
		t.Fatalf("expected claude unavailable before install, got %+v", s)
	}
	// Repeat call hits snapshot cache.
	if s := find(reg.Snapshots(ctx), "claude"); s.Status == protocol.ProviderStatusReady {
		t.Fatalf("cached claude unexpectedly ready: %+v", s)
	}
	before, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Add claude binary into PATH dir; cache must invalidate immediately.
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho 2.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A file system whose clock moves in larger steps gives both changes the same time.
	if err := os.Chtimes(dir, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if s := find(reg.Snapshots(ctx), "claude"); s.Status != protocol.ProviderStatusReady {
		t.Fatalf("expected claude ready immediately after install, got %+v", s)
	}
}

func BenchmarkClaudeStreamEventRawLine(b *testing.B) {
	startLine := []byte(`{"type":"stream_event","session_id":"sess-1","parent_tool_use_id":null,"event":{"type":"message_start","message":{"id":"msg-1","role":"assistant","model":"claude-opus-4-6"}}}`)
	blockStartLine := []byte(`{"type":"stream_event","session_id":"sess-1","parent_tool_use_id":null,"event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`)
	deltaLine := []byte(`{"type":"stream_event","session_id":"sess-1","parent_tool_use_id":null,"uuid":"u-1","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"streaming token chunk from claude model output "}}}`)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := &claudeSession{}
		s.setTurnLocked(&claudeTurn{sink: benchSink{}})
		s.handleRawLine(startLine)
		s.handleRawLine(blockStartLine)
		for i := 0; i < 2000; i++ {
			s.handleRawLine(deltaLine)
		}
	}
}

func BenchmarkCodexDeltaNotification(b *testing.B) {
	payload := json.RawMessage(`{"threadId":"th-1","turnId":"turn-1","itemId":"item-1","delta":"Here is a streaming token chunk from Codex app-server output. "}`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var total int
		for i := 0; i < 2000; i++ {
			d, ok := fastExtractCodexDelta(payload)
			if !ok {
				b.Fatal("expected fast extract")
			}
			total += len(d)
		}
		if total == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPiRPCMessageUpdate(b *testing.B) {
	frame := []byte(`{"type":"message_update","message":{"role":"assistant","content":[{"type":"text","text":"accumulated message text so far across many tokens"}]},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"streaming token chunk from pi rpc ","partial":{"role":"assistant","content":[{"type":"text","text":"accumulated"}]}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var total int
		for i := 0; i < 2000; i++ {
			kind, delta, ok := fastParsePiRPCFrame(frame)
			if !ok || kind != piFrameTextDelta {
				b.Fatalf("kind=%d ok=%v", kind, ok)
			}
			total += len(delta)
		}
		if total == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkACPHistoryReplay(b *testing.B) {
	chunks := make([]json.RawMessage, 2000)
	for i := range chunks {
		chunks[i] = json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m-1","content":{"type":"text","text":"Replayed assistant token chunk from OpenCode history. "}}}`)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		h := acpHistory{tools: make(map[string]int)}
		for _, c := range chunks {
			h.add(c)
		}
		items := h.finish()
		if len(items) != 1 || len(items[0].Text) == 0 {
			b.Fatalf("items=%d", len(items))
		}
	}
}

type recordSink struct {
	text      strings.Builder
	reasoning strings.Builder
}

func (r *recordSink) OnReasoningDelta(s string)                                                  { r.reasoning.WriteString(s) }
func (r *recordSink) OnAssistantDelta(s string)                                                  { r.text.WriteString(s) }
func (r *recordSink) OnToolCallStart(string, string, *protocol.ToolCallDetail)                   {}
func (r *recordSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {}
func (r *recordSink) OnTodos([]protocol.TodoItem)                                                {}
func (r *recordSink) OnNotice(string, string)                                                    {}
func (r *recordSink) OnUsage(protocol.SessionUsage)                                              {}

func TestClaudeFastStreamEventParity(t *testing.T) {
	lines := [][]byte{
		[]byte(`{"type":"stream_event","session_id":"sess-42","parent_tool_use_id":null,"event":{"type":"message_start","message":{"id":"m1","usage":{"input_tokens":10}}}}`),
		[]byte(`{"type":"stream_event","session_id":"sess-42","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}}`),
		[]byte(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 1\n\"quoted\""}}}`),
		[]byte(`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}`),
		[]byte(`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hello "}}}`),
		[]byte(`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"unicode \u0041"}}}`),
		[]byte(`{"type":"stream_event","parent_tool_use_id":"tool-9","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"sidechain ignored"}}}`),
	}

	var fastSink, slowSink recordSink
	sFast := &claudeSession{}
	sFast.setTurnLocked(&claudeTurn{sink: &fastSink})
	sSlow := &claudeSession{}
	sSlow.setTurnLocked(&claudeTurn{sink: &slowSink})

	for _, line := range lines {
		sFast.handleRawLine(line)
		var ev map[string]any
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatal(err)
		}
		sSlow.handle(ev)
	}
	if fastSink.text.String() != slowSink.text.String() {
		t.Fatalf("text mismatch: fast=%q slow=%q", fastSink.text.String(), slowSink.text.String())
	}
	if fastSink.reasoning.String() != slowSink.reasoning.String() {
		t.Fatalf("reasoning mismatch: fast=%q slow=%q", fastSink.reasoning.String(), slowSink.reasoning.String())
	}
	if sFast.providerSessionID != sSlow.providerSessionID {
		t.Fatalf("sessionID mismatch: fast=%q slow=%q", sFast.providerSessionID, sSlow.providerSessionID)
	}
}

func TestFastExtractCodexDeltaParity(t *testing.T) {
	cases := []struct {
		raw    string
		want   string
		wantOK bool
	}{
		{raw: `{"threadId":"t1","delta":"hello\nworld"}`, want: "hello\nworld", wantOK: true},
		{raw: `{"text":"fallback text","turnId":"t2"}`, want: "fallback text", wantOK: true},
		{raw: `{"delta":"preferred","text":"ignored"}`, want: "preferred", wantOK: true},
		{raw: `{"delta":"","text":"non-empty text"}`, want: "non-empty text", wantOK: true},
		{raw: `{"nested":{"a":[1,true,null]},"delta":"ok"}`, want: "ok", wantOK: true},
		{raw: `{"delta":"unicode \u0041"}`, wantOK: false},
	}
	for _, tc := range cases {
		got, ok := fastExtractCodexDelta([]byte(tc.raw))
		if ok != tc.wantOK || (ok && got != tc.want) {
			t.Fatalf("raw=%s got (%q,%v) want (%q,%v)", tc.raw, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestFastParsePiRPCFrameParity(t *testing.T) {
	cases := []struct {
		raw       string
		wantKind  uint8
		wantDelta string
		wantOK    bool
	}{
		{raw: `{"type":"message_update","message":{"a":[1,2]},"assistantMessageEvent":{"type":"text_delta","delta":"hi\nthere"}}`, wantKind: piFrameTextDelta, wantDelta: "hi\nthere", wantOK: true},
		{raw: `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"hmm"}}`, wantKind: piFrameThinkingDelta, wantDelta: "hmm", wantOK: true},
		{raw: `{"type":"message_update","assistantMessageEvent":{"type":"text_start"}}`, wantKind: piFrameOtherMessageUpdate, wantOK: true},
		{raw: `{"type":"response","id":"kaji-1","success":true}`, wantKind: piFrameResponse, wantOK: true},
		{raw: `{"type":"tool_execution_start","toolCallId":"c1"}`, wantKind: piFrameUnknown, wantOK: false},
	}
	for _, tc := range cases {
		kind, delta, ok := fastParsePiRPCFrame([]byte(tc.raw))
		if ok != tc.wantOK || kind != tc.wantKind || delta != tc.wantDelta {
			t.Fatalf("raw=%s got (%d,%q,%v) want (%d,%q,%v)", tc.raw, kind, delta, ok, tc.wantKind, tc.wantDelta, tc.wantOK)
		}
	}
}

func TestACPHistoryReplayParity(t *testing.T) {
	h := acpHistory{tools: make(map[string]int)}
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"user_message_chunk","messageId":"u0","content":{"type":"text","text":"<system-instructions>hidden"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"user_message_chunk","messageId":"u1","content":{"type":"text","text":"hel"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"user_message_chunk","messageId":"u1","content":{"type":"text","text":"lo"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_thought_chunk","messageId":"t1","content":{"type":"text","text":"think "}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_thought_chunk","messageId":"t1","content":{"type":"text","text":"more"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c1","title":"read","rawInput":{"path":"a.go"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","rawOutput":"ok"}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","messageId":"a1","content":{"type":"text","text":"done"}}}`))
	items := h.finish()
	if len(items) != 4 {
		t.Fatalf("got %d items: %+v", len(items), items)
	}
	if items[0].Text != "hello" || items[1].Text != "think more" || items[2].Detail.Output != "ok" || items[3].Text != "done" {
		t.Fatalf("unexpected items: %+v", items)
	}
}

func TestSkipJSONValueIterativeParity(t *testing.T) {
	validCases := []string{
		`null`,
		`true`,
		`false`,
		`0`,
		`-123.45e+6`,
		`"hello \"world\" \\ / \n\t"`,
		`{}`,
		`[]`,
		`{"a":1,"b":[true,false,null,{"c":"d","e":[1,2,3]}]}`,
		`[[[[[[[[1]]]]]]]]`,
	}
	for _, tc := range validCases {
		next, ok := skipJSONValue([]byte(tc), 0, 0)
		if !ok || next != len(tc) {
			t.Fatalf("valid %s: got next=%d ok=%v", tc, next, ok)
		}
	}
	invalidCases := []string{
		``,
		`{"a":1,}`,
		`[1,2,]`,
		`{"a" 1}`,
		`{1:2}`,
		`"unterminated`,
		`tru`,
		`1.`,
		`1e`,
		`[[[[[[[[[[[[[[[[[[[1]]]]]]]]]]]]]]]]]]]`, // depth > 16
	}
	for _, tc := range invalidCases {
		if next, ok := skipJSONValue([]byte(tc), 0, 0); ok && next == len(tc) {
			t.Fatalf("invalid %s unexpectedly accepted", tc)
		}
	}
}

func TestACPTerminalUnlimitedAndLimitedParity(t *testing.T) {
	// Unlimited mode across multiple 32 KiB slabs.
	unlim := &acpTerminal{running: true}
	var want strings.Builder
	chunk := []byte("0123456789abcdef-line-payload-你好-\n")
	for range 2500 {
		_, _ = unlim.Write(chunk)
		want.Write(chunk)
	}
	if unlim.outputString() != want.String() || unlim.truncated {
		t.Fatalf("unlimited mismatch: len=%d want=%d truncated=%v", len(unlim.outputString()), want.Len(), unlim.truncated)
	}

	// Limited mode: exact limit without truncation, then overflow wrapping multiple times.
	lim := &acpTerminal{limit: 32, running: true}
	_, _ = lim.Write([]byte("0123456789abcdef"))
	_, _ = lim.Write([]byte("ghijklmnopqrstuv"))
	if lim.truncated || lim.outputString() != "0123456789abcdefghijklmnopqrstuv" {
		t.Fatalf("exact limit: truncated=%v got=%q", lim.truncated, lim.outputString())
	}
	_, _ = lim.Write([]byte("WXYZ"))
	if !lim.truncated || lim.outputString() != "456789abcdefghijklmnopqrstuvWXYZ" {
		t.Fatalf("after wrap: truncated=%v got=%q", lim.truncated, lim.outputString())
	}
	// Oversized single write with multi-byte UTF-8 boundary.
	big := strings.Repeat("αβγ", 30) + "END"
	_, _ = lim.Write([]byte(big))
	got := lim.outputString()
	if !lim.truncated || len(got) > 32 || !strings.HasSuffix(got, "END") {
		t.Fatalf("oversized write: truncated=%v len=%d got=%q", lim.truncated, len(got), got)
	}
}

func TestACPHistoryReplayEscapedChunks(t *testing.T) {
	h := acpHistory{tools: make(map[string]int)}
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"line1\n\"quoted\"\\"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"\tline2"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":" \u0041"}}}`))
	h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"second"}}}`))
	items := h.finish()
	if len(items) != 2 {
		t.Fatalf("items=%+v", items)
	}
	if items[0].Text != "line1\n\"quoted\"\\\tline2 A" || items[1].Text != "second" {
		t.Fatalf("unexpected items: %+v", items)
	}
}

func TestClaudeListCommandsCacheInvalidatesOnNewSubdir(t *testing.T) {
	cfgDir := t.TempDir()
	cwd := t.TempDir()
	c := NewClaudeProvider(protocol.ProviderUserConf{})
	launch := LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}}
	ctx := context.Background()

	// Prime negative cache when no commands/skills dirs exist yet.
	cmds, err := c.ListCommands(ctx, cwd, launch)
	if err != nil || len(cmds) != 0 {
		t.Fatalf("initial cmds=%+v err=%v", cmds, err)
	}
	// Create previously missing project skill dir; cache must invalidate immediately.
	skillDir := filepath.Join(cwd, ".claude", "skills", "deploy")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\ndescription: Deploy app\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmds, err = c.ListCommands(ctx, cwd, launch)
	if err != nil || len(cmds) != 1 || cmds[0].Name != "/deploy" || cmds[0].Description != "Deploy app" {
		t.Fatalf("after creating skill dir: cmds=%+v err=%v", cmds, err)
	}
}
