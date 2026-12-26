//go:build !js

package thread

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
		chunks := chunksOf(big, reviewui.OutputChunk)
		if len(chunks) == 0 {
			b.Fatal("expected chunks")
		}
	}
}

func BenchmarkWorkspaceFormattingHot(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	exit0 := 0
	detail := &protocol.ToolCallDetail{
		Type:      protocol.ToolDetailEdit,
		Command:   "go test -count=1 ./apps/kaji/internal/state/...",
		FilePath:  "apps/kaji/internal/state/state.go",
		OldString: "old line content here",
		NewString: "new line content here",
		Output:    "ok  github.com/yldm-ai/kaji/apps/kaji/internal/state 0.142s",
		ExitCode:  &exit0,
	}
	sum := chatview.Summary{EditedFiles: 3, Commands: 2, ReadFiles: 5, Searches: 1, Failed: 1}
	longPrompt := strings.Repeat("Please check how the streaming pipeline handles updates across sessions and workspaces. ", 12)
	cleanLine := "go test -count=1 ./apps/kaji/internal/ui/workspace/..."
	multiline := "  go test   -count=1\n\t./apps/kaji/internal/ui/workspace/...  "
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if reviewdata.ToolOutput(detail) == "" {
			b.Fatal("empty toolOutput")
		}
		if reviewui.OneLine(cleanLine) == "" || reviewui.OneLine(multiline) == "" {
			b.Fatal("empty oneLine")
		}
		if workspace.OverviewLabel(cx, sum) == "" || phoneWorkLabel(cx, sum) == "" {
			b.Fatal("empty label")
		}
		if phoneSpan(cx, time.Duration(3725+i%60)*time.Second) == "" {
			b.Fatal("empty span")
		}
		if workspace.FormatElapsed(time.Duration(185+i%60)*time.Second) == "" {
			b.Fatal("empty elapsed")
		}
		if workspace.PromptPreview(longPrompt) == "" || !longMessage(longPrompt) {
			b.Fatal("unexpected prompt/long")
		}
	}
}

func TestPass7WorkspaceParity(t *testing.T) {
	// 1. oneLine parity vs strings.Join(strings.Fields(s), " ").
	for _, s := range []string{
		"",
		"   ",
		"go test ./...",
		"  go   test\n\t./...\r\n",
		"trailing ",
		" leading",
		"日本語\n  テスト\t文字列",
	} {
		want := strings.Join(strings.Fields(s), " ")
		if got := reviewui.OneLine(s); got != want {
			t.Errorf("oneLine(%q) = %q, want %q", s, got, want)
		}
	}

	// 2. toolOutput parity.
	exit2 := 2
	d := &protocol.ToolCallDetail{
		Command:   "go test",
		FilePath:  "a.go",
		OldString: "old",
		NewString: "new",
		Output:    "fail",
		ExitCode:  &exit2,
	}
	wantOut := "$ go test\n--- a.go\n- old\n+ new\nfail\n[exit 2]"
	if got := reviewdata.ToolOutput(d); got != wantOut {
		t.Errorf("toolOutput = %q, want %q", got, wantOut)
	}
	if got := reviewdata.ToolOutput(&protocol.ToolCallDetail{Output: "only output"}); got != "only output" {
		t.Errorf("toolOutput(only output) = %q", got)
	}
	if got := reviewdata.ToolOutput(&protocol.ToolCallDetail{Content: "fallback"}); got != "fallback" {
		t.Errorf("toolOutput(fallback) = %q", got)
	}

	// 3. formatElapsed parity.
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "0s"},
		{42 * time.Second, "42s"},
		{185 * time.Second, "3m 05s"},
		{3725 * time.Second, "1h 02m"},
	} {
		if got := workspace.FormatElapsed(tc.d); got != tc.want {
			t.Errorf("formatElapsed(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}

	// 4. upperFirst and clipEllipsis parity.
	if got := reviewdata.UpperFirst("edited 2 files"); got != "Edited 2 files" {
		t.Errorf("upperFirst = %q", got)
	}
	if got := reviewdata.UpperFirst("Already"); got != "Already" {
		t.Errorf("upperFirst(Already) = %q", got)
	}
	if got := workspace.ClipEllipsis("日本語テスト", 3); got != "日本語…" {
		t.Errorf("clipEllipsis = %q", got)
	}

	// 5. longMessage parity.
	if longMessage("short") {
		t.Error("longMessage(short) = true")
	}
	if !longMessage(strings.Repeat("a", longMessageRunes+1)) {
		t.Error("longMessage(long runes) = false")
	}
	if !longMessage(strings.Repeat("x\n", longMessageLines)) {
		t.Error("longMessage(long lines) = false")
	}
}
