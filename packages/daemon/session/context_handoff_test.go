//go:build !js

package session

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handoffRows numbers items as consecutive timeline rows starting at sequence 1.
func handoffRows(items ...protocol.TimelineItem) []protocol.TimelineRow {
	rows := make([]protocol.TimelineRow, len(items))
	for i, it := range items {
		rows[i] = protocol.TimelineRow{SessionID: "session-1", Sequence: int64(i + 1), Item: it}
	}
	return rows
}

func userItem(text string) protocol.TimelineItem {
	return protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: text}
}

func assistantItem(text string) protocol.TimelineItem {
	return protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: text}
}

func toolItem(name string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) protocol.TimelineItem {
	return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: name, ToolStatus: status, Detail: detail}
}

func exitCode(n int) *int { return &n }

func TestBuildContextHandoffKeepsFirstRequestAndNewestTurns(t *testing.T) {
	var items []protocol.TimelineItem
	for i := range 200 {
		items = append(items, userItem(fmt.Sprintf("prompt %d", i)), assistantItem(fmt.Sprintf("answer %d ", i)+strings.Repeat("x", 400)))
	}
	rows := handoffRows(items...)
	out := BuildContextHandoff(rows, ContextHandoffOptions{SessionID: "session-1", BudgetTokens: 1000, Header: "Header."})

	if len(out) > 1000*handoffCharsPerToken+2 {
		t.Fatalf("handoff of %d bytes exceeds the 1000-token budget", len(out))
	}
	if !strings.HasPrefix(out, "<chat-history-summary>\nHeader.\n\n[User] prompt 0\n[Omitted ") {
		t.Fatalf("expected the original request first, then the omission note:\n%s", out[:min(len(out), 300)])
	}
	if !strings.Contains(out, "[User] prompt 199") || !strings.Contains(out, "[Assistant] answer 199") {
		t.Fatal("the newest turn must be kept")
	}
	if strings.Contains(out, "[User] prompt 100\n") {
		t.Fatal("middle turns should be omitted on a long thread")
	}
	if strings.Index(out, "prompt 198") > strings.Index(out, "prompt 199") {
		t.Fatal("kept entries must be in chronological order")
	}
	// The omitted range starts right after the first prompt and ends right before the oldest kept entry.
	var n, from, to int
	note := out[strings.Index(out, "[Omitted "):]
	if _, err := fmt.Sscanf(note, "[Omitted %d earlier items (seq %d-%d).", &n, &from, &to); err != nil {
		t.Fatalf("unparseable omission note %q: %v", note[:80], err)
	}
	if from != 2 || n != to-from+1 {
		t.Fatalf("expected a contiguous omitted range from seq 2, got n=%d seq %d-%d", n, from, to)
	}
	if !strings.Contains(note, fmt.Sprintf(`get_session_activity tool with sessionId "session-1", sinceSeq %d and untilSeq %d`, from, to)) {
		t.Fatalf("the omission note must say how to read the omitted rows: %q", note[:200])
	}
	// Prompt i is row 2i+1 and its answer row 2i+2.
	next := fmt.Sprintf("[User] prompt %d\n", to/2)
	if (to+1)%2 == 0 {
		next = fmt.Sprintf("[Assistant] answer %d ", (to+1)/2-1)
	}
	if after := note[strings.Index(note, "]\n")+2:]; !strings.HasPrefix(after, next) {
		t.Fatalf("the entry right after the omitted range (seq %d) should follow the note, want %q", to+1, next)
	}
}

func TestBuildContextHandoffKeepsEverythingWithinBudget(t *testing.T) {
	rows := handoffRows(
		userItem("plan the work"),
		protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "secret thoughts"},
		assistantItem("done"),
	)
	out := BuildContextHandoff(rows, ContextHandoffOptions{SessionID: "session-1", BudgetTokens: 1000, Header: "Header."})
	want := "<chat-history-summary>\nHeader.\n\n[User] plan the work\n[Assistant] done\n</chat-history-summary>\n\n"
	if out != want {
		t.Fatalf("unexpected handoff:\n%q\nwant\n%q", out, want)
	}
	if BuildContextHandoff(handoffRows(protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "x"}), ContextHandoffOptions{}) != "" {
		t.Fatal("rows with nothing to hand over should produce no handoff")
	}
}

func TestBuildContextHandoffIncludesInterruptedTurn(t *testing.T) {
	partial := assistantItem("half of the refactor is")
	partial.Streaming = true
	rows := handoffRows(
		userItem("refactor the parser"),
		toolItem("Bash", protocol.ToolCallRunning, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}),
		partial,
		protocol.TimelineItem{Type: protocol.TimelineError, Text: "provider crashed:\n  exit status 2"},
		protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedStopped, Text: "Stopped after 5s"},
		userItem("photo"),
	)
	rows[5].Item.Attachments = []protocol.SessionAttachment{{Type: "image", Name: "screen.png", Data: strings.Repeat("A", 50_000)}}
	out := BuildContextHandoff(rows, ContextHandoffOptions{BudgetTokens: 1000})
	for _, want := range []string{
		"[Bash] go test ./... (interrupted)",
		"[Assistant, interrupted] half of the refactor is",
		"[Error] provider crashed: exit status 2",
		"[Interrupted] Stopped after 5s",
		"[User] photo [image: screen.png]",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "AAAA") {
		t.Fatal("attachment data must never be inlined")
	}
}

// The quick check whether a row has an entry must agree with the entry's text for every kind of row that has one.
func TestHandoffKnowsWhichRowsHaveAnEntry(t *testing.T) {
	for _, item := range []protocol.TimelineItem{
		userItem("hello"),
		userItem(" "),
		assistantItem("done"),
		toolItem("Bash", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "ls"}),
		{Type: protocol.TimelineError, Text: "provider crashed"},
		{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedStopped, Text: "Stopped after 5s"},
		{Type: protocol.TimelineReasoning, Text: "hmm"},
	} {
		if text := handoffEntryText(item); hasHandoffEntry(item) != (text != "") {
			t.Errorf("%s row: hasHandoffEntry = %v, but its text is %q", item.Type, hasHandoffEntry(item), text)
		}
	}
}

func TestBuildContextHandoffTruncatesHugeMessages(t *testing.T) {
	rows := handoffRows(
		userItem("start "+strings.Repeat("界", 20_000)),
		assistantItem("first reply"),
		assistantItem(strings.Repeat("界", 100_000)+" the end"),
	)
	out := BuildContextHandoff(rows, ContextHandoffOptions{SessionID: "session-1", BudgetTokens: 1000})
	if len(out) > 1000*handoffCharsPerToken+2 {
		t.Fatalf("handoff of %d bytes exceeds the budget", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatal("truncation must keep whole runes")
	}
	if !strings.Contains(out, "[User] start") || !strings.Contains(out, "the end") || strings.Count(out, strings.TrimSpace(chatHistoryTruncated)) != 2 {
		t.Fatalf("expected head-and-tail truncation of both huge messages:\n%s", out)
	}
	if !strings.Contains(out, "[Assistant] first reply") {
		t.Fatal("a huge newest message must not starve the entries before it")
	}
}

func TestBuildContextHandoffWorkState(t *testing.T) {
	rows := handoffRows(
		userItem("fix the build"),
		toolItem("Read", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "README.md"}),
		toolItem("Edit", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "main.go"}),
		toolItem("Bash", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go   test ./...", ExitCode: exitCode(1)}),
		toolItem("Write", protocol.ToolCallFailed, &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "denied.go"}),
		toolItem("Write", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "util.go"}),
		toolItem("Edit", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "main.go"}),
		toolItem("Bash", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./...", ExitCode: exitCode(0)}),
		toolItem("Bash", protocol.ToolCallFailed, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "make lint"}),
	)
	out := BuildContextHandoff(rows, ContextHandoffOptions{BudgetTokens: 1000})
	want := "Work state:\nChanged files:\n- util.go\n- main.go\nCommands run:\n- go test ./... (exit 0)\n- make lint (failed)\n</chat-history-summary>"
	if !strings.Contains(out, want) {
		t.Fatalf("unexpected work state in:\n%s", out)
	}
	if strings.Contains(out, "- README.md") || strings.Contains(out, "- denied.go") {
		t.Fatal("reads and failed writes are not changed files")
	}
	if got := handoffWorkState(rows, 50); strings.Contains(got, "util.go") || !strings.Contains(got, "main.go") {
		t.Fatalf("a small work-state budget should keep only the newest facts, got %q", got)
	}
}

func TestBuildContextHandoffDeltaMode(t *testing.T) {
	rows := handoffRows(
		userItem("one"),
		toolItem("Edit", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a.go"}),
		assistantItem("reply one"),
		protocol.TimelineItem{Type: protocol.TimelineProviderSwitch, Text: "Switched provider"},
		userItem("two"),
		toolItem("Edit", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "b.go"}),
		assistantItem("reply two"),
	)
	out := BuildContextHandoff(rows, ContextHandoffOptions{Mode: HandoffDelta, SinceSeq: 3, BudgetTokens: 1000, Header: "Since."})
	if strings.Contains(out, "[User] one") || strings.Contains(out, "reply one") || strings.Contains(out, "[Edit] a.go") {
		t.Fatalf("a delta handoff must leave out the turns the session already saw:\n%s", out)
	}
	if !strings.Contains(out, "Since.\n\n[User] two\n[Edit] b.go\n[Assistant] reply two") || !strings.Contains(out, "Changed files:\n- a.go\n- b.go") {
		t.Fatalf("unexpected delta handoff:\n%s", out)
	}
	if got := BuildContextHandoff(rows, ContextHandoffOptions{Mode: HandoffDelta, SinceSeq: 7}); got != "" {
		t.Fatalf("nothing new should produce no delta, got %q", got)
	}
}

func TestEffectiveHandoffTokenBudget(t *testing.T) {
	for in, want := range map[int]int{0: 16_000, -5: 16_000, 10: 1_000, 32_000: 32_000, 1_000_000: 64_000} {
		if got := (protocol.DaemonConfig{HandoffTokenBudget: in}).EffectiveHandoffTokenBudget(); got != want {
			t.Fatalf("budget %d: got %d, want %d", in, got, want)
		}
	}
}

func TestBuildContextHandoffSpecialSessionIDAndLongToolSummary(t *testing.T) {
	var items []protocol.TimelineItem
	items = append(items, userItem("initial request"))
	longCmd := "go test " + strings.Repeat("pkg/very/long/path/", 25) + "./..."
	for i := range 80 {
		items = append(items,
			toolItem("Bash", protocol.ToolCallCompleted, &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailShell,
				Command:  fmt.Sprintf("%s --run=Test%d", longCmd, i),
				ExitCode: exitCode(i % 2),
			}),
			toolItem("Edit", protocol.ToolCallCompleted, &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailEdit,
				FilePath: fmt.Sprintf("packages/daemon/session/file_%02d.go", i%35),
			}),
			assistantItem(fmt.Sprintf("step %d done", i)),
		)
	}
	rows := handoffRows(items...)
	// Session ID with quotes exercises %q fallback in omission note formatting.
	out := BuildContextHandoff(rows, ContextHandoffOptions{
		SessionID:    `sess-"quoted"`,
		BudgetTokens: 4000,
		Header:       "History.",
	})
	if !strings.Contains(out, `sessionId "sess-\"quoted\""`) {
		t.Fatalf("missing escaped sessionId in omission note:\n%s", out[:min(len(out), 400)])
	}
	if !strings.Contains(out, "Work state:\nChanged files:\n") || !strings.Contains(out, "\nCommands run:\n") {
		t.Fatalf("missing work state sections:\n%s", out[max(0, len(out)-500):])
	}
	if !strings.Contains(out, "(exit 0)") || !strings.Contains(out, "(exit 1)") {
		t.Fatalf("missing exit codes in output:\n%s", out[max(0, len(out)-600):])
	}
}
