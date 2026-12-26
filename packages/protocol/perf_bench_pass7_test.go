package protocol

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func BenchmarkExtractChangeRequestRefs_NoURL(b *testing.B) {
	text := strings.Repeat("Implemented the parser refactor, verified unit tests pass across all packages, and updated documentation notes.\n", 80)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if refs := ExtractChangeRequestRefs(text); len(refs) != 0 {
			b.Fatalf("unexpected refs: %v", refs)
		}
	}
}

func BenchmarkExtractChangeRequestRefs_NonPRURLs(b *testing.B) {
	var sb strings.Builder
	for i := range 60 {
		fmt.Fprintf(&sb, "Checking endpoint https://api.example.com/v1/items/%d and docs https://github.com/yldm-ai/kaji/blob/main/file_%d.go (see http://127.0.0.1:8080/health)\n", i, i)
	}
	text := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if refs := ExtractChangeRequestRefs(text); len(refs) != 0 {
			b.Fatalf("unexpected refs: %v", refs)
		}
	}
}

func BenchmarkExtractChangeRequestRefs_WithPRURLs(b *testing.B) {
	text := "Opened https://github.com/yldm-ai/kaji/pull/681 and also reviewed https://gitlab.com/org/group/repo/-/merge_requests/42/diffs and https://codeberg.org/alice/tool/pulls/7."
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		refs := ExtractChangeRequestRefs(text)
		if len(refs) != 3 {
			b.Fatalf("got %d refs", len(refs))
		}
	}
}

func BenchmarkParseChangeRequestURL_Miss(b *testing.B) {
	urls := []string{
		"https://github.com/yldm-ai/kaji/blob/main/packages/protocol/envelope.go",
		"https://docs.example.com/guide/getting-started",
		"http://localhost:3000/api/v1/sessions",
		"not-even-a-url",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, ok := ParseChangeRequestURL(urls[i%len(urls)]); ok {
			b.Fatal("expected miss")
		}
	}
}

func BenchmarkParseChangeRequestURL_Hit(b *testing.B) {
	urls := []string{
		"https://github.com/yldm-ai/kaji/pull/681/files",
		"https://gitlab.com/acme/sub/proj/-/merge_requests/123",
		"https://codeberg.org/user/repo/pulls/9",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, ok := ParseChangeRequestURL(urls[i%len(urls)]); !ok {
			b.Fatal("expected hit")
		}
	}
}

func BenchmarkExtractForgeRefs_NoURL(b *testing.B) {
	forge := &ForgeInfo{ID: "github", Host: "github.com", RepoPath: "yldm-ai/kaji"}
	text := strings.Repeat("Please refactor the session manager and fix the timeline sync paging logic across packages.\n", 20)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if refs := ExtractForgeRefs(text, forge); len(refs) != 0 {
			b.Fatalf("unexpected refs: %v", refs)
		}
	}
}

func BenchmarkExtractForgeRefs_WithURLs(b *testing.B) {
	forge := &ForgeInfo{ID: "github", Host: "github.com", RepoPath: "yldm-ai/kaji"}
	text := "Compare https://github.com/yldm-ai/kaji/pull/681 with https://github.com/yldm-ai/kaji/issues/120 and https://example.com/other/doc."
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if refs := ExtractForgeRefs(text, forge); len(refs) != 2 {
			b.Fatalf("got %d refs", len(refs))
		}
	}
}

func BenchmarkMatchSearchPath_GlobAll(b *testing.B) {
	paths := []string{
		"packages/daemon/session/manager.go",
		"packages/protocol/timeline_bound.go",
		"apps/web/src/components/Chat.tsx",
		"README.md",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if !MatchSearchPath("**", paths[i%len(paths)]) {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkMatchSearchPath_Literal(b *testing.B) {
	paths := []string{
		"packages/daemon/session/manager.go",
		"packages/protocol/timeline_bound.go",
		"apps/web/src/components/Chat.tsx",
		"packages/daemon/git/diff.go",
	}
	b.Run("Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			if !MatchSearchPath("packages/daemon", paths[i&1*0]) {
				b.Fatal("expected hit")
			}
		}
	})
	b.Run("Miss", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			if MatchSearchPath("cmd/kaji/main.go", paths[i%len(paths)]) {
				b.Fatal("expected miss")
			}
		}
	})
	b.Run("BaseName", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			if !MatchSearchPath("manager.go", paths[0]) {
				b.Fatal("expected match")
			}
			_ = i
		}
	})
}

func BenchmarkCleanSearchPath(b *testing.B) {
	paths := []string{
		"packages/daemon/session/manager.go",
		"packages/protocol/timeline_bound.go",
		"./packages/daemon/git/diff.go",
		"src/components/App.tsx",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if s := CleanSearchPath(paths[i%len(paths)]); s == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkNormalizeBotHandle(b *testing.B) {
	inputs := []string{"reviewer-bot", "@Code_Reviewer 2!", "  alice_bot  ", "my--super__bot--name"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if h := NormalizeBotHandle(inputs[i%len(inputs)]); h == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkBotMentions(b *testing.B) {
	noAt := strings.Repeat("Regular discussion message without any mention handles in it at all. ", 10)
	withAt := "Hey @reviewer and @qa_bot please check user@example.com and tell @everyone about the fix."
	b.Run("Extract_NoAt", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if m := ExtractBotMentions(noAt); len(m) != 0 {
				b.Fatal("unexpected")
			}
		}
	})
	b.Run("Extract_WithAt", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if m := ExtractBotMentions(withAt); len(m) != 3 {
				b.Fatalf("got %v", m)
			}
		}
	})
	b.Run("Broadcast_NoAt", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if HasBroadcastMention(noAt) {
				b.Fatal("unexpected")
			}
		}
	})
	b.Run("Broadcast_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if !HasBroadcastMention(withAt) {
				b.Fatal("expected hit")
			}
		}
	})
}

func BenchmarkExpandMcpSecrets(b *testing.B) {
	secrets := map[string]string{"API_TOKEN": "tok-123", "WORKSPACE_KEY": "wk-456"}
	plainCfg := McpServerConfig{
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp/work"},
		Env:     map[string]string{"NODE_ENV": "production", "LOG_LEVEL": "info"},
	}
	secretCfg := McpServerConfig{
		URL:     "https://mcp.example.com/sse",
		Headers: map[string]string{"Authorization": "Bearer ${API_TOKEN}", "X-Key": "${WORKSPACE_KEY}"},
	}
	b.Run("Plain", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_, missing := ExpandMcpSecrets(plainCfg, secrets)
			if len(missing) != 0 {
				b.Fatal(missing)
			}
		}
	})
	b.Run("WithSecrets", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_, missing := ExpandMcpSecrets(secretCfg, secrets)
			if len(missing) != 0 {
				b.Fatal(missing)
			}
		}
	})
}

func BenchmarkConversationMarkdown_200Rows(b *testing.B) {
	snap := SessionSnapshot{Title: "Optimize backend", Provider: "claude"}
	rows := make([]TimelineRow, 200)
	now := time.Now().UTC()
	for i := range rows {
		switch i % 3 {
		case 0:
			rows[i] = TimelineRow{Sequence: int64(i + 1), Timestamp: now, Item: TimelineItem{Type: TimelineUserMessage, Text: "Please check the diff and run tests."}}
		case 1:
			rows[i] = TimelineRow{Sequence: int64(i + 1), Timestamp: now, Item: TimelineItem{Type: TimelineToolCall, ToolName: "Bash", ToolStatus: ToolCallCompleted}}
		default:
			rows[i] = TimelineRow{Sequence: int64(i + 1), Timestamp: now, Item: TimelineItem{Type: TimelineAssistantMessage, Text: "All tests passed with zero regressions across the affected packages."}}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if out := ConversationMarkdown(snap, rows); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkHostLabels(b *testing.B) {
	labels := map[string]string{"os": "darwin", "arch": "arm64", "gpu": "apple", "tier": "primary"}
	b.Run("Format", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if s := FormatHostLabels(labels); s == "" {
				b.Fatal("empty")
			}
		}
	})
	b.Run("Parse", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if m, err := ParseHostLabels("os=darwin, arch=arm64, gpu=apple, tier=primary"); err != nil || len(m) != 4 {
				b.Fatalf("err=%v m=%v", err, m)
			}
		}
	})
}
