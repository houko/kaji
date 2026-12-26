//go:build !js

package workspace

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/delimited"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startBenchReviewHost(b *testing.B, update protocol.ReviewNotesUpdate) string {
	b.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			if json.Unmarshal(data, &env) != nil {
				continue
			}
			var out protocol.Envelope
			switch env.Type {
			case protocol.EnvelopeHello:
				out.Type = protocol.EnvelopeStatus
				out.Payload, _ = json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "host"})
			case protocol.EnvelopeSession:
				var sm protocol.SessionMessage
				if json.Unmarshal(env.Payload, &sm) != nil || sm.RequestID == "" {
					continue
				}
				reply := protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: sm.RequestID, Error: "refused"}
				if sm.Type == protocol.MsgReviewNoteUpsertReq {
					reply.Type, reply.Error = "answer", ""
					reply.Data, _ = json.Marshal(update)
				}
				out.Type = protocol.EnvelopeSession
				out.Payload, _ = json.Marshal(reply)
			default:
				continue
			}
			raw, _ := json.Marshal(out)
			if conn.Write(r.Context(), websocket.MessageText, raw) != nil {
				return
			}
		}
	}))
	b.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

// BenchmarkExtractFileLinkTokens500 measures regex file-link extraction across 500 assistant messages.
func BenchmarkExtractFileLinkTokens500(b *testing.B) {
	msgs := make([]string, 500)
	for i := range msgs {
		if i%4 == 0 {
			msgs[i] = fmt.Sprintf("Updated `apps/kaji/internal/ui/workspace/chat_pane.go:120` and `apps/kaji/internal/state/state.go:45` to handle case %d cleanly.", i)
		} else {
			msgs[i] = strings.Repeat("The implementation preserves layout stability and avoids blocking the main UI goroutine during streaming updates. ", 6)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		total := 0
		for _, m := range msgs {
			total += len(extractFileLinkTokens(m))
		}
		if total == 0 {
			b.Fatal("expected matches")
		}
	}
}

// BenchmarkPlainDocument500Lines measures building a plain TextView document from a 500-line prompt.
func BenchmarkPlainDocument500Lines(b *testing.B) {
	var sb strings.Builder
	for i := range 500 {
		fmt.Fprintf(&sb, "Line %03d: please inspect the module layout and explain how events flow through the system.\n", i)
	}
	text := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc := plainDocument(text)
		if len(doc.Blocks) != 1 {
			b.Fatalf("got %d blocks", len(doc.Blocks))
		}
	}
}

// BenchmarkComposerCompletions5000Files measures "@" file mention filtering over 5,000 workspace files.
func BenchmarkComposerCompletions5000Files(b *testing.B) {
	files := make([]protocol.FileEntry, 5000)
	for i := range files {
		files[i] = protocol.FileEntry{
			Name: fmt.Sprintf("module_%04d.go", i),
			Path: fmt.Sprintf("apps/kaji/internal/pkg_%02d/sub_%02d/module_%04d.go", i%50, i%20, i),
		}
	}
	files[4990] = protocol.FileEntry{Name: "diff_notes.go", Path: "apps/kaji/internal/ui/workspace/diff_notes.go"}
	files[4995] = protocol.FileEntry{Name: "diff_files.go", Path: "apps/kaji/internal/ui/workspace/diff_files.go"}
	src := completionSources{Files: files}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := completions(triggerMention, "Diff_Files", src)
		if len(got) == 0 {
			b.Fatal("expected match")
		}
	}
}

// BenchmarkEditorFindCount5000Lines measures the editor find bar match counting on a 5,000-line file.
func BenchmarkEditorFindCount5000Lines(b *testing.B) {
	var sb strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&sb, "func handleWorkspaceEvent%04d(ctx context.Context, workspaceID string) error { return nil }\n", i)
	}
	content := sb.String()
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.OpenFilePath.Set("large.go")
		s.OpenFileContent.Set(content)
		s.OpenFileOriginal.Set(content)
		s.PaneFindOpen.Set(true)
		s.PaneFindQuery.Set("workspace")
		return editorPane(cx, s)
	}, nsgotest.Size(900, 700), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	queries := []string{"workspace", "WorkspaceID", "context.Context", "handleWorkspace"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		q := queries[i%len(queries)]
		app.Post(func() { s.PaneFindQuery.Set(q) })
		app.Settle()
	}
}

// BenchmarkChatStreamingUpdate200Rows measures appending streaming tokens to an active 200-row conversation.
func BenchmarkChatStreamingUpdate200Rows(b *testing.B) {
	now := time.Now()
	rows := make([]protocol.TimelineRow, 0, 200)
	bigOut := strings.Repeat("ok  github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace 0.123s\n", 400)
	for i := range 199 {
		seq := int64(i + 1)
		switch i % 4 {
		case 0:
			rows = append(rows, protocol.TimelineRow{
				SessionID: "se-1", Sequence: seq, Timestamp: now,
				Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: fmt.Sprintf("User prompt %d\nLine 2 of prompt\nLine 3 of prompt", i)},
			})
		case 1, 2:
			rows = append(rows, protocol.TimelineRow{
				SessionID: "se-1", Sequence: seq, Timestamp: now,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "shell",
					ToolStatus: protocol.ToolCallCompleted,
					Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./...", Output: bigOut},
				},
			})
		case 3:
			rows = append(rows, protocol.TimelineRow{
				SessionID: "se-1", Sequence: seq, Timestamp: now,
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: fmt.Sprintf("Finished step %d. Checked `apps/kaji/internal/ui/workspace/chat_pane.go:10` and verified tests.", i),
				},
			})
		}
	}
	rows = append(rows, protocol.TimelineRow{
		SessionID: "se-1", Sequence: 200, Timestamp: now,
		Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Streaming reply: ", Streaming: true},
	})

	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main"}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Provider: "claude", Status: protocol.SessionStatusRunning}})
		s.SelectedWorkspaceID.Set("ws-1")
		s.SelectedSessionID.Set("se-1")
		s.TimelineSignal("se-1").Set(rows)
		conv := chat.NewConversationState(cx)
		ac := newSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
		return chatPane(cx, s, ac)
	}, nsgotest.Size(900, 800), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.TimelineRow, len(rows))
		copy(next, rows)
		next[len(next)-1].Item.Text = fmt.Sprintf("Streaming reply chunk %d with details.", i)
		app.Post(func() { s.TimelineSignal("se-1").Set(next) })
		app.Settle()
	}
}

// BenchmarkDiffReviewNotes200Files measures per-file review note anchoring across 200 changed diff files.
func BenchmarkDiffReviewNotes200Files(b *testing.B) {
	files := make([]protocol.CheckoutDiffFile, 200)
	fileBody := strings.Repeat("func example() { return }\n", 80)
	for i := range files {
		files[i] = protocol.CheckoutDiffFile{
			Path:       fmt.Sprintf("pkg/mod_%02d/file_%03d.go", i%20, i),
			Status:     "modified",
			Additions:  10,
			Deletions:  4,
			OldContent: fileBody,
			NewContent: fileBody + "// changed\n",
		}
	}
	notes := make([]protocol.ReviewNote, 50)
	for i := range notes {
		notes[i] = protocol.ReviewNote{
			ID:          fmt.Sprintf("note-%02d", i),
			WorkspaceID: "ws-1",
			File:        files[i*4].Path,
			Side:        protocol.ReviewNoteSideNew,
			StartLine:   10,
			EndLine:     12,
			AnchorText:  "func example() { return }",
			Body:        fmt.Sprintf("Check note %d", i),
		}
	}
	hostURL := startBenchReviewHost(b, protocol.ReviewNotesUpdate{WorkspaceID: "ws-1", Notes: notes})
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: hostURL, SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		s.SelectedWorkspaceID.Set("ws-1")
		s.DiffFiles.Set(files)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitUntil(3*time.Second, func() bool { return s.Client() != nil })
	app.Post(func() { s.ReviewNotes.Add(notes[0]) })
	app.WaitUntil(3*time.Second, func() bool { return len(s.ReviewNotes.Selected()) == len(notes) })

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		total := 0
		app.Post(func() {
			for i := range files {
				p := files[i].Path
				anns := reviewNoteAnnotations(s, func() string { return p })()
				total += len(anns)
			}
		})
		app.Settle()
		if total != len(notes) {
			b.Fatalf("got %d annotations, want %d", total, len(notes))
		}
	}
}

// BenchmarkDiffFilesViewUpdate120 measures mounting and updating a 120-file diff stack with 30 review notes.
func BenchmarkDiffFilesViewUpdate120(b *testing.B) {
	files := make([]protocol.CheckoutDiffFile, 120)
	fileBody := strings.Repeat("func example() { return }\n", 40)
	for i := range files {
		files[i] = protocol.CheckoutDiffFile{
			Path:       fmt.Sprintf("pkg/mod_%02d/file_%03d.go", i%15, i),
			Status:     "modified",
			Additions:  4,
			Deletions:  2,
			OldContent: fileBody,
			NewContent: fileBody + "// changed\n",
		}
	}
	notes := make([]protocol.ReviewNote, 30)
	for i := range notes {
		notes[i] = protocol.ReviewNote{
			ID:          fmt.Sprintf("note-%02d", i),
			WorkspaceID: "ws-1",
			File:        files[i*4].Path,
			Side:        protocol.ReviewNoteSideNew,
			StartLine:   5,
			EndLine:     6,
			AnchorText:  "func example() { return }",
			Body:        fmt.Sprintf("Check note %d", i),
		}
	}
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%03d", i), Title: fmt.Sprintf("WS %d", i), Cwd: "/repo"}
	}
	workspaces[199].ID = "ws-1"
	hostURL := startBenchReviewHost(b, protocol.ReviewNotesUpdate{WorkspaceID: "ws-1", Notes: notes})
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: hostURL, SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.SelectedWorkspaceID.Set("ws-1")
		s.DiffFiles.Set(files)
		return diffPane(cx, s)
	}, nsgotest.Size(1200, 800), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitUntil(3*time.Second, func() bool { return s.Client() != nil })
	app.Post(func() { s.ReviewNotes.Add(notes[0]) })
	app.WaitUntil(3*time.Second, func() bool { return len(s.ReviewNotes.Selected()) == len(notes) })
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.CheckoutDiffFile, len(files))
		copy(next, files)
		next[0].Additions = 4 + (i % 10)
		next[0].NewContent = fmt.Sprintf("%s// rev %d\n", fileBody, i)
		app.Post(func() { s.DiffFiles.Set(next) })
		app.Settle()
	}
}

// BenchmarkBrowserConsoleMerge200 measures merging page console lines with user eval lines and flattening words.
func BenchmarkBrowserConsoleMerge200(b *testing.B) {
	page := make([]consoleLine, 200)
	for i := range page {
		page[i] = consoleLine{
			key:   fmt.Sprintf("page-%d", i+1),
			text:  fmt.Sprintf("console message line %d (http://localhost:3000/app.js:%d)", i, i+10),
			level: "log",
			at:    float64(1000 + i*10),
		}
	}
	own := make([]consoleLine, 20)
	for i := range own {
		own[i] = consoleLine{
			key:  fmt.Sprintf("own-%d", i+1),
			text: fmt.Sprintf("> expr %d", i),
			at:   float64(1005 + i*100),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		var merged []consoleLine
		if i%2 == 0 {
			merged = mergeConsole(nil, page)
		} else {
			merged = mergeConsole(own, page)
		}
		if len(merged) == 0 {
			b.Fatal("expected merged lines")
		}
		if i%8 == 0 {
			_ = consoleWords(merged)
		}
	}
}

// BenchmarkTableColumnsAndReveal measures CSV table column sizing, UTF-16 line offset lookup, and editor reveal selection.
func BenchmarkTableColumnsAndReveal(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("id,name,email,amount,status,region,created_at,updated_at,notes,score\n")
	for i := range 300 {
		fmt.Fprintf(&sb, "%d,User %d,user%d@example.com,%.2f,active,us-east-1,2026-12-01,2026-12-25,regular account note %d,%d\n",
			i, i, i, float64(i)*12.34, i, i%100)
	}
	csvText := sb.String()
	tbl := delimited.Parse(csvText, false)
	lines := strings.Split(csvText, "\n")
	rev := state.EditorReveal{Path: "data.csv", Line: 50, Column: 8, EndLine: 52, EndColumn: 0}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cols := tableColumns(tbl)
		if len(cols) != 10 {
			b.Fatalf("cols = %d", len(cols))
		}
		_ = lineOffset(csvText, 50, 24)
		_ = revealSelection(rev, len(lines), func(i int) string { return lines[i] })
	}
}

// BenchmarkPhoneThreadStreaming200Rows measures appending streaming tokens to an active 200-row phone conversation.
func BenchmarkPhoneThreadStreaming200Rows(b *testing.B) {
	now := time.Now()
	rows := make([]protocol.TimelineRow, 0, 200)
	exit1 := 1
	for i := range 199 {
		seq := int64(i + 1)
		switch i % 4 {
		case 0:
			rows = append(rows, protocol.TimelineRow{
				SessionID: "se-1", Sequence: seq, Timestamp: now.Add(time.Duration(i) * time.Second),
				Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: fmt.Sprintf("User prompt %d", i)},
			})
		case 1, 2:
			status := protocol.ToolCallCompleted
			var ec *int
			if i%16 == 1 {
				ec = &exit1
			}
			rows = append(rows, protocol.TimelineRow{
				SessionID: "se-1", Sequence: seq, Timestamp: now.Add(time.Duration(i) * time.Second),
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "shell",
					ToolStatus: status,
					Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./...", ExitCode: ec},
				},
			})
		case 3:
			rows = append(rows, protocol.TimelineRow{
				SessionID: "se-1", Sequence: seq, Timestamp: now.Add(time.Duration(i) * time.Second),
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: fmt.Sprintf("Finished step %d.", i),
				},
			})
		}
	}
	rows = append(rows, protocol.TimelineRow{
		SessionID: "se-1", Sequence: 200, Timestamp: now.Add(200 * time.Second),
		Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Streaming reply: ", Streaming: true},
	})

	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main"}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Provider: "claude", Status: protocol.SessionStatusRunning}})
		s.SelectedWorkspaceID.Set("ws-1")
		s.SelectedSessionID.Set("se-1")
		s.TimelineSignal("se-1").Set(rows)
		return PhoneView(cx, s)
	}, nsgotest.Size(390, 844), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.TimelineRow, len(rows))
		copy(next, rows)
		next[len(next)-1].Item.Text = fmt.Sprintf("Streaming reply chunk %d with details.", i)
		app.Post(func() { s.TimelineSignal("se-1").Set(next) })
		app.Settle()
	}
}

// BenchmarkStepChunksAndTail measures chunking a 2,000-line tool log for mobile outputPage.
func BenchmarkStepChunksAndTail(b *testing.B) {
	big := strings.Repeat("FAIL\tgithub.com/yldm-ai/kaji/apps/kaji/internal/state\t0.421s\n", 2000)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		chunks := chunksOf(big, outputChunk)
		if len(chunks) == 0 {
			b.Fatal("expected chunks")
		}
	}
}

func TestCountCaseInsensitiveMatchesEquivalence(t *testing.T) {
	texts := []string{
		"",
		"aaaaa",
		"Hello World HELLO world",
		"func handleWorkspaceEvent(workspaceID string) error { return nil }",
		"regex chars: .*+?()[]{}|^$\\. and .*+? again",
		"Unicode Kelvin \u212a and long s \u017f and café Café 日本語",
	}
	queries := []string{
		"", "a", "aa", "aaa", "hello", "WORKSPACE", ".*+?", "[a-z]",
		"k", "s", "café", "CAFÉ", "日本語", "notfound",
	}
	for _, text := range texts {
		for _, q := range queries {
			got := countCaseInsensitiveMatches(text, q)
			want := 0
			if q != "" {
				want = len(findPattern(q).FindAllStringIndex(text, -1))
			}
			if got != want {
				t.Errorf("countCaseInsensitiveMatches(%q, %q) = %d, want %d", text, q, got, want)
			}
		}
	}
}

func TestContainsFoldEquivalence(t *testing.T) {
	cases := [][2]string{
		{"apps/kaji/internal/ui/workspace/diff_files.go", "diff_files"},
		{"apps/kaji/internal/ui/workspace/Diff_Files.go", "diff_files"},
		{"apps/kaji/internal/ui/workspace/diff_files.go", ""},
		{"short", "longerquery"},
		{"Café Menu", "café"},
		{"abcABC", "cab"},
		{"abc", "xyz"},
	}
	for _, tc := range cases {
		s, q := tc[0], strings.ToLower(tc[1])
		got := containsFold(s, q)
		want := strings.Contains(strings.ToLower(s), q)
		if got != want {
			t.Errorf("containsFold(%q, %q) = %v, want %v", s, q, got, want)
		}
	}
}

func TestPlainDocumentCases(t *testing.T) {
	for _, text := range []string{"", "single line", "a\nb", "\n", "a\n\nb\n"} {
		doc := plainDocument(text)
		if len(doc.Blocks) != 1 {
			t.Fatalf("plainDocument(%q): got %d blocks", text, len(doc.Blocks))
		}
	}
	doc := plainDocument("one\n\ntwo\n")
	if len(doc.Blocks) != 1 {
		t.Fatalf("got %d blocks", len(doc.Blocks))
	}
}

func TestHasToolOutputEquivalence(t *testing.T) {
	zero := 0
	cases := []*protocol.ToolCallDetail{
		nil,
		{},
		{Command: "ls"},
		{OldString: "a"},
		{NewString: "b"},
		{Output: "ok"},
		{ExitCode: &zero},
		{Content: "hello"},
	}
	for i, d := range cases {
		if got, want := hasToolOutput(d), toolOutput(d) != ""; got != want {
			t.Errorf("case %d: hasToolOutput = %v, want %v", i, got, want)
		}
	}
}

func TestExtractFileLinkTokensEquivalence(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"plain text without ticks", nil},
		{"unclosed `foo.go", nil},
		{"Updated `apps/kaji/internal/ui/workspace/chat_pane.go:120` and `apps/kaji/internal/state/state.go:45:12`.", []string{"apps/kaji/internal/ui/workspace/chat_pane.go:120", "apps/kaji/internal/state/state.go:45:12"}},
		{"duplicate `a.go` and `a.go` and `http.go` and `b.ts:10`", []string{"a.go", "b.ts:10"}},
		{"odd ticks `not a path `real/file.py:9` end", []string{"real/file.py:9"}},
		{"bad ext `foo.exe` and trailing colon `foo.go:` and good `x/y.yaml`", []string{"x/y.yaml"}},
	}
	for _, tc := range cases {
		got := extractFileLinkTokens(tc.text)
		if len(got) != len(tc.want) {
			t.Errorf("extractFileLinkTokens(%q) = %v, want %v", tc.text, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("extractFileLinkTokens(%q)[%d] = %q, want %q", tc.text, i, got[i], tc.want[i])
			}
		}
	}
	if got := diffLanguageForPath("pkg/mod_00/file_001.go"); got != "go" {
		t.Errorf("diffLanguageForPath(.go) = %q, want go", got)
	}
	if got := diffLanguageForPath("Makefile"); got != "Makefile" {
		t.Errorf("diffLanguageForPath(Makefile) = %q, want Makefile", got)
	}
}

func TestCachedAnnotationsByFileParity(t *testing.T) {
	notes := []protocol.ReviewNote{
		{ID: "n1", File: "a.go", Side: protocol.ReviewNoteSideNew, EndLine: 10},
		{ID: "n2", File: "b.go", Side: protocol.ReviewNoteSideOld, EndLine: 3},
		{ID: "n3", File: "a.go", Side: protocol.ReviewNoteSideNew, EndLine: 25},
	}
	byFile := cachedAnnotationsByFile(notes)
	if len(byFile) != 2 || len(byFile["a.go"]) != 2 || len(byFile["b.go"]) != 1 {
		t.Fatalf("unexpected byFile: %+v", byFile)
	}
	if got := cachedAnnotationsByFile(notes); len(got["a.go"]) != 2 || got["a.go"][0].ID != "n1" || got["a.go"][1].Line != 25 || got["b.go"][0].ID != "n2" {
		t.Fatalf("cache hit mismatch: %+v", got)
	}
	// Fresh slice with updated notes invalidates cache cleanly.
	updated := []protocol.ReviewNote{{ID: "n4", File: "c.go", Side: protocol.ReviewNoteSideNew, EndLine: 7}}
	byFile2 := cachedAnnotationsByFile(updated)
	if len(byFile2) != 1 || len(byFile2["c.go"]) != 1 || byFile2["c.go"][0].ID != "n4" {
		t.Fatalf("cache invalidation mismatch: %+v", byFile2)
	}
}

func TestPass4WorkspaceParity(t *testing.T) {
	// 1. orderDiffFiles preserves staged + unstaged pairs under the same path.
	files := []protocol.CheckoutDiffFile{
		{Path: "b.go", Staged: false},
		{Path: "a.go", Staged: true},
		{Path: "a.go", Staged: false},
		{Path: "gen.pb.go", Generated: true},
	}
	ordered := orderDiffFiles(files, nil)
	if len(ordered) != 4 || ordered[0].Path != "a.go" || !ordered[0].Staged || ordered[1].Path != "a.go" || ordered[1].Staged || ordered[2].Path != "b.go" || ordered[3].Path != "gen.pb.go" {
		t.Fatalf("unexpected orderDiffFiles: %+v", ordered)
	}

	// 2. isFileLinkPathByte table parity across all 256 byte values.
	for c := 0; c < 256; c++ {
		b := byte(c)
		want := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '.' || b == '/' || b == '-'
		if got := isFileLinkPathByte(b); got != want {
			t.Errorf("isFileLinkPathByte(%d) = %v, want %v", c, got, want)
		}
	}

	// 3. SWAR isASCIIString parity.
	for _, s := range []string{"", "short", strings.Repeat("abcdefgh", 5), strings.Repeat("abcdefgh", 4) + "é", "日本語" + strings.Repeat("a", 16)} {
		want := true
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 {
				want = false
				break
			}
		}
		if got := isASCIIString(s); got != want {
			t.Errorf("isASCIIString(%q) = %v, want %v", s, got, want)
		}
	}
}
