//go:build !js

package providers

import (
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAntigravityToolCall(t *testing.T) {
	_, d := AntigravityToolCall(ACPToolCall{Name: "run_command", Input: map[string]any{"CommandLine": "ls"}, Output: map[string]any{"output": "a\n", "exit_code": 0.0}}, nil)
	if d == nil || d.Type != protocol.ToolDetailShell || d.Command != "ls" || d.Output != "a\n" || d.ExitCode == nil || *d.ExitCode != 0 {
		t.Fatalf("run_command: %+v", d)
	}
	_, d = AntigravityToolCall(ACPToolCall{Title: "Read", Kind: "read", Locations: []string{"/w/main.go"}}, nil)
	if d == nil || d.Type != protocol.ToolDetailRead || d.FilePath != "/w/main.go" {
		t.Fatalf("read: %+v", d)
	}
	name, d := AntigravityToolCall(ACPToolCall{Name: "mcp_github_list_issues", Input: map[string]any{"repo": "x", "toolSummary": "s"}, MCPServers: []string{"github", "git"}}, nil)
	if name != "github.list_issues" || d.RawInput["toolSummary"] != nil || d.RawInput["repo"] != "x" {
		t.Fatalf("mcp: %q %+v", name, d)
	}
	if name, _ := AntigravityToolCall(ACPToolCall{Name: "mcp_a_b_c", MCPServers: []string{"a", "a_b"}}, nil); name != "mcp_a_b_c" {
		t.Fatalf("ambiguous server must keep the wire name, got %q", name)
	}
	if _, d := AntigravityToolCall(ACPToolCall{Name: "other", Kind: "edit"}, nil); d != nil {
		t.Fatal("unknown tools keep the generic mapping")
	}
}

func TestHermesToolCallRecoversCommand(t *testing.T) {
	start := ACPToolCall{Kind: "execute", Title: "terminal: git status", Content: []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "$ git status"}}}}
	_, d := HermesToolCall(start, nil)
	if d == nil || d.Command != "git status" {
		t.Fatalf("start: %+v", d)
	}
	done := start
	done.Content = []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "clean"}}}
	_, d = HermesToolCall(done, &start)
	if d == nil || d.Command != "git status" || d.Output != "clean" {
		t.Fatalf("completed: %+v", d)
	}
	if _, d := HermesToolCall(ACPToolCall{Kind: "read"}, nil); d != nil {
		t.Fatal("non-terminal calls pass through")
	}
}

func TestHopliteRunPhase(t *testing.T) {
	sink := newRecordingSink()
	phase := func(p any) bool {
		b, _ := json.Marshal(map[string]any{"runId": "r1", "phase": p, "label": nil})
		return HopliteRunPhase("_hoplite/run_phase", b, sink)
	}
	if !phase("provisioning") || sink.tools["hoplite-run-phase:r1"] != protocol.ToolCallRunning {
		t.Fatalf("running phase: %+v", sink.tools)
	}
	if !phase(nil) || sink.tools["hoplite-run-phase:r1"] != protocol.ToolCallCompleted {
		t.Fatalf("finished phase: %+v", sink.tools)
	}
	if HopliteRunPhase("other", nil, sink) {
		t.Fatal("other notifications are not handled")
	}
}
