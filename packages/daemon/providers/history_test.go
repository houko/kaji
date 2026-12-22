//go:build !js

package providers

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProviderSessionHistoryParsing(t *testing.T) {
	dir := t.TempDir()

	// 1. Claude Code JSONL transcript (user + thinking + tool_use + tool_result + assistant)
	claudePath := filepath.Join(dir, "claude-sess-1.jsonl")
	claudeJSONL := `{"type":"user","message":{"role":"user","content":"Fix the bug in main.go"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Inspecting main.go first"},{"type":"tool_use","id":"tc-1","name":"Read","input":{"file_path":"main.go"}}]}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tc-1","content":"package main\nfunc main(){}","is_error":false}]}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Fixed main.go successfully."}]}}
`
	if err := os.WriteFile(claudePath, []byte(claudeJSONL), 0o644); err != nil {
		t.Fatal(err)
	}
	cItems, err := parseClaudeJSONLFile(claudePath)
	if err != nil {
		t.Fatalf("parseClaudeJSONLFile: %v", err)
	}
	if len(cItems) != 4 {
		t.Fatalf("expected 4 Claude timeline items, got %d: %+v", len(cItems), cItems)
	}
	if cItems[0].Type != protocol.TimelineUserMessage || cItems[1].Type != protocol.TimelineReasoning || cItems[2].Type != protocol.TimelineToolCall || cItems[3].Type != protocol.TimelineAssistantMessage {
		t.Fatalf("unexpected Claude item sequence: %+v", cItems)
	}
	if cItems[2].Detail == nil || cItems[2].Detail.Output != "package main\nfunc main(){}" {
		t.Fatalf("expected paired tool_result output on Claude tool call, got %+v", cItems[2].Detail)
	}

	// 2. Codex JSONL transcript (response_item + function_call + function_call_output + assistant)
	codexPath := filepath.Join(dir, "codex-sess-1.jsonl")
	codexJSONL := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Run tests"}]}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"Need to run go test"}]}}
{"type":"response_item","payload":{"type":"function_call","call_id":"fc-1","name":"shell","arguments":"{\"command\":\"go test ./...\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"fc-1","output":"PASS"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"All tests pass."}]}}
`
	if err := os.WriteFile(codexPath, []byte(codexJSONL), 0o644); err != nil {
		t.Fatal(err)
	}
	cxItems, err := parseCodexJSONLFile(codexPath)
	if err != nil {
		t.Fatalf("parseCodexJSONLFile: %v", err)
	}
	if len(cxItems) != 4 {
		t.Fatalf("expected 4 Codex timeline items, got %d: %+v", len(cxItems), cxItems)
	}
	if cxItems[2].Detail == nil || cxItems[2].Detail.Output != "PASS" {
		t.Fatalf("expected paired function_call_output on Codex tool call, got %+v", cxItems[2].Detail)
	}
}
