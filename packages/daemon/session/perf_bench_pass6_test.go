//go:build !js

package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkRepeatGuard_IdenticalShell(b *testing.B) {
	output := strings.Repeat("FAIL\tgithub.com/yldm-ai/kaji/packages/daemon/session\t0.123s\n", 80)
	in := &protocol.ToolCallDetail{
		Type:     protocol.ToolDetailShell,
		Command:  "go test ./packages/daemon/session/...",
		Cwd:      "/workspace/repo",
		RawInput: map[string]any{"command": "go test ./packages/daemon/session/...", "timeout": 120000},
	}
	exit1 := 1
	out := &protocol.ToolCallDetail{
		Type:     protocol.ToolDetailPlainText,
		ExitCode: &exit1,
		Output:   output,
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		g := repeatGuard{max: 5}
		id := "call-1"
		g.started(id, in, now)
		if g.finished(id, "Bash", protocol.ToolCallFailed, out, now) {
			b.Fatalf("unexpected stop at %d", i)
		}
		g.started("call-2", in, now)
		if g.finished("call-2", "Bash", protocol.ToolCallFailed, out, now) {
			b.Fatalf("unexpected stop at %d", i)
		}
	}
}

func BenchmarkRepeatGuard_WaitsOrActs(b *testing.B) {
	cases := []struct {
		tool string
		in   *protocol.ToolCallDetail
	}{
		{"Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./pkg/..."}},
		{"Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "gh pr checks 42"}},
		{"mcp__kaji__get_session_status", &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"id": "se-1"}}},
		{"mcp__kaji__edit_file", &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "main.go"}},
		{"BashOutput", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, RawInput: map[string]any{"bash_id": "1"}}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, tc := range cases {
			_ = waitsOrActs(tc.tool, tc.in)
		}
	}
}

func BenchmarkPermissionRules_GrantOf_ToolOnly(b *testing.B) {
	cwd := b.TempDir()
	rules := []protocol.PermissionRule{
		{ID: "r1", Tool: "Read"},
		{ID: "r2", Tool: "Glob"},
		{ID: "r3", Tool: "Grep"},
		{ID: "r4", Tool: "Edit"},
		{ID: "r5", Tool: "Write"},
		{ID: "r6", Tool: "Bash"},
	}
	req := protocol.SessionPermissionRequest{
		ToolName: "Bash",
		Command:  "go test -v -run TestFoo ./packages/daemon/session/...",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if g := grantOf(rules, req, cwd); g != toolGranted {
			b.Fatalf("got %v, want toolGranted", g)
		}
	}
}

func BenchmarkPermissionRules_GrantOf_CommandMatch(b *testing.B) {
	cwd := b.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "sub"), 0o755); err != nil {
		b.Fatal(err)
	}
	rules := []protocol.PermissionRule{
		{ID: "r1", Tool: "Read"},
		{ID: "r2", Command: "git status"},
		{ID: "r3", Command: "git diff"},
		{ID: "r4", Command: "go vet"},
		{ID: "r5", Command: "go build"},
		{ID: "r6", Command: "go test"},
	}
	req := protocol.SessionPermissionRequest{
		ToolName: "Bash",
		Command:  "go test -run TestFoo ./packages/daemon/session/...",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if g := grantOf(rules, req, cwd); g != commandGranted {
			b.Fatalf("got %v, want commandGranted", g)
		}
	}
}

func BenchmarkCommandActivity_SimpleShell(b *testing.B) {
	cmds := []*protocol.ToolCallDetail{
		{Type: protocol.ToolDetailShell, Command: "go test -race ./packages/daemon/session/..."},
		{Type: protocol.ToolDetailShell, Command: "git status --short"},
		{Type: protocol.ToolDetailShell, Command: "cargo clippy --workspace"},
		{Type: protocol.ToolDetailShell, Command: "rg -n 'func Foo' packages/"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, d := range cmds {
			if k := callActivity("Bash", d); k == "" {
				b.Fatal("empty activity")
			}
		}
	}
}

func BenchmarkWorkFolder_WorkedIn_NonGitShell(b *testing.B) {
	exit0 := 0
	cmds := []*protocol.ToolCallDetail{
		{Type: protocol.ToolDetailShell, Command: "go test ./packages/daemon/session/...", ExitCode: &exit0},
		{Type: protocol.ToolDetailShell, Command: "rg -n 'pattern' packages/daemon/", ExitCode: &exit0},
		{Type: protocol.ToolDetailShell, Command: "npm run typecheck && npm run lint", ExitCode: &exit0},
		{Type: protocol.ToolDetailShell, Command: "cat README.md | head -n 40", ExitCode: &exit0},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, d := range cmds {
			if dir := workedIn(d, "/workspace/repo"); dir != "" {
				b.Fatalf("unexpected dir %q", dir)
			}
		}
	}
}

func BenchmarkWorkFolder_WorkedIn_GitShell(b *testing.B) {
	exit0 := 0
	d := &protocol.ToolCallDetail{
		Type:     protocol.ToolDetailShell,
		Command:  "cd sub && git commit -m fix",
		ExitCode: &exit0,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if dir := workedIn(d, "/workspace/repo"); dir == "" {
			b.Fatal("expected dir")
		}
	}
}

func BenchmarkClassifyUsageLimit(b *testing.B) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	errs := []error{
		errors.New("API Error: 529 Overloaded. This is a server-side issue, usually temporary."),
		errors.New("You've hit your usage limit. Try again in 2h 15m."),
		errors.New("billing_error: credit balance is too low"),
		errors.New("claude exited with error: exit status 1"),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, err := range errs {
			_, _ = classifyUsageLimit(err, nil, now)
		}
	}
}

func BenchmarkWorthRecap_160Rows(b *testing.B) {
	rows := make([]protocol.TimelineRow, 160)
	for i := range rows {
		typ := protocol.TimelineAssistantMessage
		switch i % 4 {
		case 0:
			typ = protocol.TimelineUserMessage
		case 1, 2:
			typ = protocol.TimelineToolCall
		}
		rows[i] = protocol.TimelineRow{
			Epoch:    1,
			Sequence: int64(i + 1),
			Item:     protocol.TimelineItem{Type: typ, ID: fmt.Sprintf("r-%d", i)},
		}
	}
	last := &protocol.SessionRecap{Epoch: 1, Sequence: 150}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !worthRecap(rows, last) {
			b.Fatal("expected worthRecap=true")
		}
	}
}
