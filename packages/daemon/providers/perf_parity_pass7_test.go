//go:build !js

package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ollama/ollama/api"
	"github.com/ollama/ollama/openai"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNormalizeToolDetailParity(t *testing.T) {
	refNormalize := func(name string, input map[string]any) *protocol.ToolCallDetail {
		low := strings.ToLower(name)
		d := &protocol.ToolCallDetail{RawInput: input}
		switch {
		case low == "task" || low == "agent":
			d.Type = protocol.ToolDetailSubAgent
			d.Description = firstString(input, "description")
			d.Content = firstString(input, "prompt")
		case strings.Contains(low, "bash") || strings.Contains(low, "shell") || strings.Contains(low, "exec") || strings.Contains(low, "command"):
			d.Type = protocol.ToolDetailShell
			d.Command, _ = input["command"].(string)
			d.Description, _ = input["description"].(string)
		case strings.Contains(low, "read") || strings.Contains(low, "view"):
			d.Type = protocol.ToolDetailRead
			d.FilePath = firstString(input, "file_path", "path")
		case strings.Contains(low, "edit") || strings.Contains(low, "replace"):
			d.Type = protocol.ToolDetailEdit
			d.FilePath = firstString(input, "file_path", "path")
			d.OldString, _ = input["old_string"].(string)
			d.NewString, _ = input["new_string"].(string)
		case strings.Contains(low, "write") || strings.Contains(low, "create"):
			d.Type = protocol.ToolDetailWrite
			d.FilePath = firstString(input, "file_path", "path")
			d.Content, _ = input["content"].(string)
		case strings.Contains(low, "grep") || strings.Contains(low, "glob") || strings.Contains(low, "search"):
			d.Type = protocol.ToolDetailSearch
			d.Query = firstString(input, "pattern", "query")
			d.FilePath = firstString(input, "path")
		case strings.Contains(low, "fetch") || strings.Contains(low, "web"):
			d.Type = protocol.ToolDetailFetch
			d.URL = firstString(input, "url", "query")
		default:
			d.Type = protocol.ToolDetailUnknown
		}
		return d
	}

	input := map[string]any{
		"command": "ls", "description": "desc", "prompt": "p", "file_path": "a.go",
		"path": "b.go", "old_string": "old", "new_string": "new", "content": "body",
		"pattern": "pat", "query": "q", "url": "https://example.com",
	}
	names := []string{
		"", "Task", "task", "AGENT", "subtask", "Bash", "bash", "run_command", "exec_command",
		"shell", "Read", "read_file", "view_file", "Edit", "replace_file_content",
		"Write", "write_to_file", "create_file", "Grep", "Glob", "web_search", "WebSearch",
		"WebFetch", "fetch_url", "mcp__kaji__list_sessions", "read_and_exec", "CustomTool",
	}
	for _, name := range names {
		got := normalizeToolDetail(name, input)
		want := refNormalize(name, input)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("normalizeToolDetail(%q) = %+v, want %+v", name, got, want)
		}
	}
}

func TestCodexNoteThreadParity(t *testing.T) {
	cases := []string{
		`{"threadId":"th-1","delta":"hi"}`,
		`{"delta":"hi","threadId":"th-2"}`,
		`{"nested":{"threadId":"wrong"},"threadId":"th-3"}`,
		`{"arr":[1,2,{"a":"b"}],"itemId":"i1","threadId":"th-4"}`,
		`{"threadId":"th-\u0035"}`,
		`{"delta":"no thread"}`,
		`{}`,
		`invalid`,
	}
	for _, raw := range cases {
		var note struct {
			ThreadID string `json:"threadId"`
		}
		_ = json.Unmarshal([]byte(raw), &note)
		if got := codexNoteThread([]byte(raw)); got != note.ThreadID {
			t.Errorf("codexNoteThread(%s) = %q, want %q", raw, got, note.ThreadID)
		}
	}
}

func TestOllamaStreamEventParity(t *testing.T) {
	chunks := []api.ChatResponse{
		{Model: "qwen3:8b", Message: api.Message{Role: "assistant", Content: "Hello <world> & \"quotes\"\n"}, Done: false},
		{Model: "qwen3:8b", Message: api.Message{Role: "assistant", Content: "more"}, Done: false},
		{Model: "qwen3:8b", Message: api.Message{Role: "assistant"}, Done: true, DoneReason: "stop"},
	}

	var gotBuf bytes.Buffer
	s := ollamaStream{w: &gotBuf, id: "chatcmpl-1", usage: true}
	for _, r := range chunks {
		if err := s.write(r); err != nil {
			t.Fatal(err)
		}
	}

	// Reference output using json.Marshal + fmt.Fprintf.
	var wantBuf bytes.Buffer
	begun, called := false, false
	writeRef := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&wantBuf, "data: %s\n\n", raw)
	}
	for _, r := range chunks {
		first := !begun
		begun = true
		for _, c := range openai.ToStreamChunks("chatcmpl-1", r, first) {
			called = called || len(c.Choices[0].Delta.ToolCalls) > 0
			writeRef(c)
		}
		if r.Done {
			end := openai.FinishChunk("chatcmpl-1", r, called)
			writeRef(end)
			usage := openai.ToUsage(r)
			end.Usage, end.Choices = &usage, []openai.ChunkChoice{}
			writeRef(end)
		}
	}
	if gotBuf.String() != wantBuf.String() {
		t.Fatalf("ollamaStream parity mismatch:\ngot:\n%s\nwant:\n%s", gotBuf.String(), wantBuf.String())
	}
}

func TestHEIFSniffAndNameParity(t *testing.T) {
	brands := []string{"heic", "heix", "heim", "heis", "mif1", "msf1", "avif", "avis", "mp41", "isom", "HEIC"}
	for _, brand := range brands {
		hdr := append([]byte{0, 0, 0, 24, 'f', 't', 'y', 'p'}, []byte(brand)...)
		want := slices.Contains([]string{"heic", "heix", "heim", "heis", "mif1", "msf1", "avif", "avis"}, brand)
		if got := isHEIF(hdr); got != want {
			t.Errorf("isHEIF(%q) = %v, want %v", brand, got, want)
		}
	}
	if isHEIF([]byte("short")) || isHEIF([]byte("\x89PNG\r\n\x1a\n0000")) {
		t.Fatal("non-HEIF matched")
	}
	for path, want := range map[string]bool{
		"a.heic": true, "a.HEIC": true, "a.HeIf": true, "a.AVIF": true,
		"a.jpg": false, "a.png": false, "heic": false, ".heic": true,
	} {
		if got := namesHEIF(path); got != want {
			t.Errorf("namesHEIF(%q) = %v, want %v", path, got, want)
		}
	}
}
