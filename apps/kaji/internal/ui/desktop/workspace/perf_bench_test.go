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
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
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
		ac := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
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
				anns := workspace.ReviewNoteAnnotations(s, func() string { return p })()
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
				want = len(workspace.FindPattern(q).FindAllStringIndex(text, -1))
			}
			if got != want {
				t.Errorf("countCaseInsensitiveMatches(%q, %q) = %d, want %d", text, q, got, want)
			}
		}
	}
}

func BenchmarkComposerTracksHot_2000Rows_500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%d", i),
			WorkspaceID: fmt.Sprintf("ws-%d", i%200),
			Status:      protocol.SessionStatusIdle,
		}
	}
	s.Sessions.Set(sessions)
	rows := make([]protocol.TimelineRow, 2000)
	for i := range rows {
		rows[i] = protocol.TimelineRow{
			SessionID: "se-0",
			Sequence:  int64(i + 1),
			Item:      protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "chunk"},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if len(latestTodos(rows)) != 0 {
			b.Fatal("expected no todos")
		}
		if len(workspace.ChildSessions(s, "se-0")) != 0 {
			b.Fatal("expected no children")
		}
	}
}
