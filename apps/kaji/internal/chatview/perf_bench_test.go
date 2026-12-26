package chatview

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchChatRows(turns, rowsPerTurn int) []protocol.TimelineRow {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	rows := make([]protocol.TimelineRow, 0, turns*rowsPerTurn)
	var seq int64 = 1
	for turn := 0; turn < turns; turn++ {
		turnID := fmt.Sprintf("turn-%d", turn)
		rows = append(rows, protocol.TimelineRow{
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:   protocol.TimelineUserMessage,
				TurnID: turnID,
				Text:   fmt.Sprintf("Implement feature %d", turn),
			},
		})
		seq++
		for r := 1; r < rowsPerTurn-1; r++ {
			var item protocol.TimelineItem
			switch r % 6 {
			case 0:
				item = protocol.TimelineItem{Type: protocol.TimelineReasoning, TurnID: turnID, Text: "Thinking step"}
			case 1:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Read", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: fmt.Sprintf("internal/pkg%d/file%d.go", turn%8, r%4)}}
			case 2:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: fmt.Sprintf("internal/pkg%d/file%d.go", turn%8, r%3)}}
			case 3:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}}
			case 4:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "mcp__web_search", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Query: "golang slices"}}
			case 5:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Grep", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "TimelineRow"}}
			}
			rows = append(rows, protocol.TimelineRow{
				Sequence:  seq,
				Timestamp: t0.Add(time.Duration(seq) * time.Second),
				Item:      item,
			})
			seq++
		}
		rows = append(rows, protocol.TimelineRow{
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				TurnID:    turnID,
				Text:      fmt.Sprintf("Done with feature %d.", turn),
				Streaming: turn == turns-1,
			},
		})
		seq++
	}
	return rows
}

func BenchmarkProjectCollapseTurns_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows[len(rows)-1].Item.Text = "Streaming token update"
		entries := Project(rows, DisplayCollapseTurns, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkProjectCollapseTurns_2000Rows_Expanded(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	expanded := func(hostSeq int64) bool { return hostSeq%40 == 1 }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries := Project(rows, DisplayCollapseTurns, false, expanded)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkProjectCollapseToolCalls_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries := Project(rows, DisplayCollapseToolCalls, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkPhoneTurns_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries := PhoneTurns(rows, true, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkSummarize_100Calls(b *testing.B) {
	rows := makeBenchChatRows(1, 102)
	calls := rows[1 : len(rows)-1]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := Summarize(calls)
		if !s.HasWork() {
			b.Fatal("expected work")
		}
	}
}

func BenchmarkClassifyLink(b *testing.B) {
	cases := []string{
		"https://github.com/yldm-ai/kaji/pull/123",
		"apps/kaji/internal/state/state.go:3284",
		"/repo/kaji/apps/kaji/internal/chatview/projection.go#L42-L80",
		"file:///repo/kaji/README.md#L10",
		"#section-anchor",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ClassifyLink(cases[i%len(cases)], "/repo/kaji")
	}
}

func BenchmarkSplitPlaceAndFileReference(b *testing.B) {
	cases := []string{
		"apps/kaji/internal/state/state.go:3284",
		"apps/kaji/internal/chatview/links.go:12:4-28:16",
		"apps/kaji/internal/chatview/projection.go#L42C3-L80C12",
		"/repo/kaji/apps/kaji/internal/ui/workspace/chat_pane.go:120-145",
		"apps/kaji/internal/ui/workspace/diff_files.go",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink Place
	for i := 0; i < b.N; i++ {
		raw := cases[i%len(cases)]
		_, at := SplitPlace(raw)
		l := FileReference(raw, "/repo/kaji")
		_ = l.Place.String()
		sink = at
	}
	_ = sink
}

func BenchmarkUnreadEntry_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	entries := Project(rows, DisplayCollapseTurns, false, nil)
	lastSeq := rows[len(rows)-1].Sequence
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Alternate between unread near tail (80%) and all-read (20%).
		if i%5 == 0 {
			if got := UnreadEntry(entries, lastSeq, lastSeq); got != "" {
				b.Fatalf("expected empty, got %q", got)
			}
		} else {
			if got := UnreadEntry(entries, lastSeq-40, lastSeq); got == "" {
				b.Fatal("expected unread entry")
			}
		}
	}
}

func BenchmarkSummarize_100Calls_WithFailed(b *testing.B) {
	rows := makeBenchChatRows(1, 102)
	calls := rows[1 : len(rows)-1]
	exit1 := 1
	exit0 := 0
	for i := range calls {
		if calls[i].Item.Type != protocol.TimelineToolCall {
			continue
		}
		if i%7 == 0 {
			calls[i].Item.ToolStatus = protocol.ToolCallFailed
		} else if calls[i].Item.Detail != nil && calls[i].Item.Detail.Type == protocol.ToolDetailShell {
			if i%3 == 0 {
				calls[i].Item.Detail.ExitCode = &exit1
			} else {
				calls[i].Item.Detail.ExitCode = &exit0
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := Summarize(calls)
		if s.Failed == 0 {
			b.Fatal("expected failed calls")
		}
	}
}

func BenchmarkProjectCollapseTurns_2000Rows_ClonedSliceStream(b *testing.B) {
	base := makeBenchChatRows(100, 20)
	exit1 := 1
	for i := range base {
		if base[i].Item.Type == protocol.TimelineToolCall && i%13 == 0 {
			base[i].Item.ToolStatus = protocol.ToolCallFailed
		} else if base[i].Item.Detail != nil && base[i].Item.Detail.Type == protocol.ToolDetailShell && i%11 == 0 {
			base[i].Item.Detail.ExitCode = &exit1
		}
	}
	// Insert a cut-short turn row before the latest turn.
	base[len(base)-21].Item = protocol.TimelineItem{
		Type:           protocol.TimelineTurnInterrupted,
		TurnID:         base[len(base)-21].Item.TurnID,
		Interrupted:    protocol.TurnInterruptedStopped,
		TurnDurationMs: 4200,
	}
	// Pre-allocate two distinct slice copies so every iteration presents a new backing pointer.
	copyA := make([]protocol.TimelineRow, len(base))
	copyB := make([]protocol.TimelineRow, len(base))
	copy(copyA, base)
	copy(copyB, base)
	slicesPair := [2][]protocol.TimelineRow{copyA, copyB}
	tokens := [2]string{"Streaming token A", "Streaming token B"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows := slicesPair[i&1]
		rows[len(rows)-1].Item.Text = tokens[(i>>1)&1]
		entries := Project(rows, DisplayCollapseTurns, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkPhoneSteps_100Rows(b *testing.B) {
	rows := makeBenchChatRows(1, 102)
	calls := rows[1 : len(rows)-1]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		steps := Steps(calls)
		failed := 0
		for j := range steps {
			if steps[j].Failed() {
				failed++
			}
		}
		if len(steps) == 0 || failed < 0 {
			b.Fatal("unexpected")
		}
	}
}

func BenchmarkLineDelta(b *testing.B) {
	prefix := strings.Repeat("func unchangedLine() int { return 42 }\n", 80)
	suffix := strings.Repeat("var tailValue = true\n", 80)
	before := prefix + "old1\nold2\nold3\n" + suffix
	after := prefix + "new1\nnew2\nnew3\nnew4\nnew5\n" + suffix
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		add, rem := LineDelta(before, after)
		if add != 5 || rem != 3 {
			b.Fatalf("got +%d -%d", add, rem)
		}
	}
}

func BenchmarkEventOf_Preview(b *testing.B) {
	rows := []protocol.TimelineRow{
		{
			Sequence: 10,
			Item: protocol.TimelineItem{
				Type:     protocol.TimelineToolCall,
				CallID:   "kaji-session-message:evt-1",
				ToolName: "session_errored",
				Detail: &protocol.ToolCallDetail{
					Description: "Worker Session",
					SubAgentID:  "se-child-42",
					Output:      "Session se-child-42 errored:\n<details>\nError: connection reset by peer while streaming\nstack line 1\nstack line 2\nstack line 3\n</details>\n",
				},
			},
		},
		{
			Sequence: 11,
			Item: protocol.TimelineItem{
				Type:     protocol.TimelineToolCall,
				CallID:   "kaji-session-message:evt-2",
				ToolName: "session_message",
				Detail: &protocol.ToolCallDetail{
					Description: "Reviewer",
					SubAgentID:  "se-rev-9",
					Output:      "Session se-rev-9 says:\n<message>\nAll checks passed on branch.\nExtra details line 1\nExtra details line 2\n</message>",
				},
			},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e, ok := EventOf(rows[i&1])
		if !ok || e.Preview == "" {
			b.Fatal("expected preview")
		}
	}
}

func BenchmarkClosingReply_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	rows[len(rows)-1].Item.Streaming = false
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r, ok := ClosingReply(rows)
		if !ok || r.Sequence == 0 {
			b.Fatal("expected closing reply")
		}
	}
}

func BenchmarkPromptsAndSentMessages_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := Prompts(rows)
		s := SentMessages(rows)
		if len(p) == 0 || len(s) != len(p) {
			b.Fatalf("prompts=%d sent=%d", len(p), len(s))
		}
	}
}

func TestClassifyLinkAndDirectSearchFastPathParity(t *testing.T) {
	cases := []struct {
		href string
		root string
		want Link
	}{
		{"file:///repo/kaji/README.md#L10", "/repo/kaji", Link{Kind: LinkFile, Path: "README.md", Place: Place{Line: 10}}},
		{"file:///other/a//b/../c.go#L42-L50", "/repo/kaji", Link{Kind: LinkFile, Path: "/other/a/c.go", Place: Place{Line: 42, EndLine: 50}}},
		{"file:///repo/kaji/with%20space.md#L3", "/repo/kaji", Link{Kind: LinkFile, Path: "with space.md", Place: Place{Line: 3}}},
		{"./apps/kaji/main.go:12:4", "/repo/kaji", Link{Kind: LinkFile, Path: "apps/kaji/main.go", Place: Place{Line: 12, Column: 4}}},
		{"apps/kaji/main.go:12-20", "/repo/kaji", Link{Kind: LinkFile, Path: "apps/kaji/main.go", Place: Place{Line: 12, EndLine: 20}}},
		{"https://example.com/a:10", "/repo/kaji", Link{Kind: LinkExternal, URL: "https://example.com/a:10"}},
	}
	for _, tc := range cases {
		if got := ClassifyLink(tc.href, tc.root); got != tc.want {
			t.Errorf("ClassifyLink(%q, %q) = %+v, want %+v", tc.href, tc.root, got, tc.want)
		}
	}
	searchCases := map[string]bool{
		"web_search":       true,
		"WEB_SEARCH":       true,
		"mcp__web_search":  true,
		"  llm_context ":   true,
		"tool.LLM_Context": true,
		"myweb_search":     false,
		"search":           false,
	}
	for name, want := range searchCases {
		if got := isDirectSearchTool(name); got != want {
			t.Errorf("isDirectSearchTool(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestPass6ChatviewParity(t *testing.T) {
	// 1. SplitPlace / Place.String / overflow / FileReference parity.
	placeCases := []struct {
		raw      string
		wantBase string
		want     Place
		wantStr  string
	}{
		{"a.go:12", "a.go", Place{Line: 12}, ":12"},
		{"a.go:12:4", "a.go", Place{Line: 12, Column: 4}, ":12:4"},
		{"a.go:12-20", "a.go", Place{Line: 12, EndLine: 20}, ":12-20"},
		{"a.go:12:4-14:2", "a.go", Place{Line: 12, Column: 4, EndLine: 14, EndColumn: 2}, ":12:4-14:2"},
		{"a.go#L12C4-L14C2", "a.go", Place{Line: 12, Column: 4, EndLine: 14, EndColumn: 2}, ":12:4-14:2"},
		{"a.go:12-5", "a.go", Place{Line: 12}, ":12"},
		{"a.go:12:4-12:2", "a.go", Place{Line: 12, Column: 4}, ":12:4"},
		{"a.go:0", "a.go", Place{}, ""},
		{"a.go:999999999999999999999999999", "a.go:999999999999999999999999999", Place{}, ""},
		{"a.go#L999999999999999999999999999", "a.go#L999999999999999999999999999", Place{}, ""},
		{"a.go#notaline", "a.go#notaline", Place{}, ""},
	}
	for _, tc := range placeCases {
		gotBase, gotPlace := SplitPlace(tc.raw)
		if gotBase != tc.wantBase || gotPlace != tc.want {
			t.Errorf("SplitPlace(%q) = (%q, %+v), want (%q, %+v)", tc.raw, gotBase, gotPlace, tc.wantBase, tc.want)
		}
		if s := gotPlace.String(); s != tc.wantStr {
			t.Errorf("Place(%+v).String() = %q, want %q", gotPlace, s, tc.wantStr)
		}
	}

	// 2. LineDelta zero-alloc parity vs strings.Split reference.
	refDelta := func(before, after string) (int, int) {
		split := func(s string) []string {
			if s == "" {
				return nil
			}
			return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
		}
		a, b := split(before), split(after)
		for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
			a, b = a[1:], b[1:]
		}
		for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
			a, b = a[:len(a)-1], b[:len(b)-1]
		}
		return len(b), len(a)
	}
	samples := []string{"", "\n", "\n\n", "a", "a\n", "a\nb", "a\nb\n", "a\nc\nb\n", "x\na\nb\ny\n", "a\n\nb\n"}
	for _, a := range samples {
		for _, b := range samples {
			ga, gr := LineDelta(a, b)
			wa, wr := refDelta(a, b)
			if ga != wa || gr != wr {
				t.Errorf("LineDelta(%q, %q) = (+%d,-%d), want (+%d,-%d)", a, b, ga, gr, wa, wr)
			}
		}
	}

	// 3. Steps contiguous + discontiguous read merging around Todo updates.
	readRow := func(seq int64, f string) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Read", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: f}}}
	}
	todoRow := func(seq int64, text string) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineTodo, Todos: []protocol.TodoItem{{ID: "1", Content: text}}}}
	}
	stepRows := []protocol.TimelineRow{readRow(1, "a.go"), readRow(2, "b.go"), todoRow(3, "t1"), readRow(4, "c.go"), todoRow(5, "t2"), readRow(6, "d.go")}
	steps := Steps(stepRows)
	if len(steps) != 3 || len(steps[0].Rows) != 2 || len(steps[1].Rows) != 1 || steps[1].Rows[0].Sequence != 5 || len(steps[2].Rows) != 2 || steps[2].Rows[0].Sequence != 4 || steps[2].Rows[1].Sequence != 6 {
		t.Fatalf("unexpected Steps: %+v", steps)
	}

	// 4. UnreadEntry binary search parity against linear reference.
	refUnread := func(entries []Entry, read, opened int64) string {
		for i := range entries {
			e := &entries[i]
			first := e.HostSeq + 1
			switch e.Kind {
			case EntryToolGroup:
				first = e.Calls[0].Sequence
			case EntryRow:
				first = e.Row.Sequence
			}
			if first > opened {
				return ""
			}
			if first > read && !(e.Kind == EntryRow && e.Row.Item.Type == protocol.TimelineUserMessage) {
				return e.Key
			}
		}
		return ""
	}
	rows := makeBenchChatRows(20, 10)
	for _, disp := range []Display{DisplayFull, DisplayCollapseToolCalls, DisplayCollapseTurns} {
		entries := Project(rows, disp, false, func(seq int64) bool { return seq%40 == 1 })
		for read := int64(0); read <= 210; read += 7 {
			for opened := read; opened <= 210; opened += 11 {
				got := UnreadEntry(entries, read, opened)
				want := refUnread(entries, read, opened)
				if got != want {
					t.Fatalf("UnreadEntry(disp=%s, read=%d, opened=%d) = %q, want %q", disp, read, opened, got, want)
				}
			}
		}
	}

	// 5. Cache invalidates on in-place Detail.ExitCode and Item.Interrupted changes, and hits on cloned slices.
	base := makeBenchChatRows(5, 20) // 100 rows
	exit0, exit1 := 0, 1
	for i := range base {
		if base[i].Item.Detail != nil && base[i].Item.Detail.Type == protocol.ToolDetailShell {
			base[i].Item.Detail.ExitCode = &exit0
		}
	}
	p1 := Project(base, DisplayCollapseTurns, true, nil)
	cloned := make([]protocol.TimelineRow, len(base))
	copy(cloned, base)
	cloned[len(cloned)-1].Item.Text = "next token"
	p2 := Project(cloned, DisplayCollapseTurns, true, nil)
	if len(p2) != len(p1) || p2[len(p2)-1].Row.Item.Text != "next token" {
		t.Fatalf("cloned slice cache mismatch")
	}
	// Mutate a settled shell ExitCode in place -> Summary.Failed must reflect it.
	for i := 1; i < 19; i++ {
		if cloned[i].Item.Detail != nil && cloned[i].Item.Detail.Type == protocol.ToolDetailShell {
			cloned[i].Item.Detail.ExitCode = &exit1
			break
		}
	}
	p3 := Project(cloned, DisplayCollapseTurns, true, nil)
	if p3[1].Summary.Failed == 0 {
		t.Fatalf("expected cache to invalidate on ExitCode mutation, got Summary=%+v", p3[1].Summary)
	}
}

func TestPass7ChatviewParity(t *testing.T) {
	refEventPreview := func(text, sessionID string) string {
		for i, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "<") || i == 0 && sessionID != "" && strings.HasPrefix(line, "Session "+sessionID+" ") {
				continue
			}
			return strings.TrimPrefix(line, "Error: ")
		}
		return ""
	}
	cases := [][2]string{
		{"Session se-1 errored:\n<tag>\nError: boom\nmore", "se-1"},
		{"Session se-1 errored:\n\nplain line", "se-1"},
		{"Session se-1other:\nnext", "se-1"},
		{"<only-tag>\n   \n", "se-1"},
		{"Error: direct failure", ""},
		{"", "se-1"},
	}
	for _, tc := range cases {
		if got, want := eventPreview(tc[0], tc[1]), refEventPreview(tc[0], tc[1]); got != want {
			t.Errorf("eventPreview(%q, %q) = %q, want %q", tc[0], tc[1], got, want)
		}
	}
}
