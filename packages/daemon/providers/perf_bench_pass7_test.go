//go:build !js

package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ollama/ollama/api"
)

func BenchmarkNormalizeToolDetail_Common(b *testing.B) {
	cases := []struct {
		name  string
		input map[string]any
	}{
		{"Bash", map[string]any{"command": "go test ./...", "description": "Run tests"}},
		{"Read", map[string]any{"file_path": "packages/daemon/session/manager.go"}},
		{"Edit", map[string]any{"file_path": "packages/daemon/git/diff.go", "old_string": "a", "new_string": "b"}},
		{"Write", map[string]any{"file_path": "out.txt", "content": "hello"}},
		{"Grep", map[string]any{"pattern": "func ", "path": "packages/"}},
		{"Glob", map[string]any{"pattern": "**/*.go", "path": "packages/"}},
		{"Task", map[string]any{"description": "Inspect code", "prompt": "Find bugs"}},
		{"WebFetch", map[string]any{"url": "https://example.com"}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		tc := cases[i%len(cases)]
		if d := normalizeToolDetail(tc.name, tc.input); d == nil {
			b.Fatal("nil detail")
		}
	}
}

func BenchmarkCodexNoteThread(b *testing.B) {
	firstKey := []byte(`{"threadId":"th-12345678-1234-1234-1234-123456789abc","turnId":"turn-1","itemId":"item-1","delta":"hello world "}`)
	secondKey := []byte(`{"itemId":"item-1","turnId":"turn-1","threadId":"th-12345678-1234-1234-1234-123456789abc","delta":"hello world "}`)
	b.Run("FirstKey", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if tid := codexNoteThread(firstKey); tid == "" {
				b.Fatal("empty")
			}
		}
	})
	b.Run("SecondKey", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if tid := codexNoteThread(secondKey); tid == "" {
				b.Fatal("empty")
			}
		}
	})
}

func BenchmarkOllamaStreamEvents_500Chunks(b *testing.B) {
	chunk := api.ChatResponse{
		Model:   "qwen3:8b",
		Message: api.Message{Role: "assistant", Content: "streaming token chunk from local ollama model "},
		Done:    false,
	}
	doneChunk := api.ChatResponse{
		Model:   "qwen3:8b",
		Message: api.Message{Role: "assistant"},
		Done:    true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := ollamaStream{w: io.Discard, id: "chatcmpl-bench", usage: true}
		for range 500 {
			if err := s.write(chunk); err != nil {
				b.Fatal(err)
			}
		}
		if err := s.write(doneChunk); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHEIFSniffAndName(b *testing.B) {
	pngHdr := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	heicHdr := []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic")
	paths := []string{"IMG_1024.HEIC", "screenshot.png", "photo.jpg", "clip.AVIF"}
	b.Run("isHEIF_Miss", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if isHEIF(pngHdr) {
				b.Fatal("unexpected")
			}
		}
	})
	b.Run("isHEIF_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if !isHEIF(heicHdr) {
				b.Fatal("expected hit")
			}
		}
	})
	b.Run("namesHEIF", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			_ = namesHEIF(paths[i%len(paths)])
		}
	})
}

func BenchmarkParseClaudeJSONL_500Lines(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	var buf bytes.Buffer
	for i := range 500 {
		switch i % 5 {
		case 0:
			fmt.Fprintf(&buf, `{"type":"progress","timestamp":"2026-12-26T00:00:00Z","data":{"type":"hook_progress","step":%d}}`+"\n", i)
		case 1:
			fmt.Fprintf(&buf, `{"type":"user","isSidechain":true,"message":{"role":"user","content":"sidechain msg %d"}}`+"\n", i)
		case 2:
			fmt.Fprintf(&buf, `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Please inspect file_%d.go and explain how it works."}]}}`+"\n", i)
		case 3:
			fmt.Fprintf(&buf, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Checking file %d"},{"type":"tool_use","id":"call-%d","name":"Read","input":{"file_path":"pkg/file_%d.go"}},{"type":"text","text":"I read file_%d.go."}]}}`+"\n", i, i, i, i)
		case 4:
			fmt.Fprintf(&buf, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-%d","content":"package pkg\nfunc Foo() {}\n"}]}}`+"\n", i-1)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := parseClaudeJSONLFile(path)
		if err != nil || len(items) == 0 {
			b.Fatalf("items=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkParseCodexJSONL_500Lines(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	var buf bytes.Buffer
	for i := range 500 {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&buf, `{"type":"event_msg","payload":{"type":"user_message","message":"Fix bug %d in parser"}}`+"\n", i)
		case 1:
			args, _ := json.Marshal(map[string]any{"command": fmt.Sprintf("go test ./pkg_%d", i)})
			fmt.Fprintf(&buf, `{"type":"response_item","payload":{"type":"function_call","call_id":"fc-%d","name":"shell","arguments":%q}}`+"\n", i, string(args))
		case 2:
			fmt.Fprintf(&buf, `{"type":"response_item","payload":{"type":"function_call_output","call_id":"fc-%d","output":"ok pkg 0.1s"}}`+"\n", i-1)
		case 3:
			fmt.Fprintf(&buf, `{"type":"event_msg","payload":{"type":"agent_message","message":"Verified fix %d and all tests pass."}}`+"\n", i)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := parseCodexJSONLFile(path)
		if err != nil || len(items) == 0 {
			b.Fatalf("items=%d err=%v", len(items), err)
		}
	}
}
