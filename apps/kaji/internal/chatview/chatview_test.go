package chatview

import (
	"reflect"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func user(seq int64, text string) protocol.TimelineRow {
	return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: text}}
}

func reply(seq int64, text string) protocol.TimelineRow {
	return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: text}}
}

func thought(seq int64) protocol.TimelineRow {
	return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "thinking"}}
}

func tool(seq int64, name string, kind protocol.ToolCallDetailType, file string, status protocol.ToolCallStatus) protocol.TimelineRow {
	return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: name, ToolStatus: status, Detail: &protocol.ToolCallDetail{Type: kind, FilePath: file}}}
}

func todo(seq int64) protocol.TimelineRow {
	return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineTodo}}
}

func keys(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Key
	}
	return out
}

func demoTurn(base int64, status protocol.ToolCallStatus) []protocol.TimelineRow {
	return []protocol.TimelineRow{
		user(base, "inspect"),
		thought(base + 1),
		todo(base + 2),
		tool(base+3, "Search", protocol.ToolDetailSearch, "", protocol.ToolCallCompleted),
		tool(base+4, "Edit", protocol.ToolDetailEdit, "main.go", status),
		tool(base+5, "Edit", protocol.ToolDetailEdit, "main.go", protocol.ToolCallCompleted),
		tool(base+6, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted),
		reply(base+7, "done"),
	}
}

func TestProjectFullKeepsEveryRow(t *testing.T) {
	rows := demoTurn(1, protocol.ToolCallCompleted)
	got := Project(rows, DisplayFull, false, nil)
	if len(got) != len(rows) {
		t.Fatalf("full display: %d entries, want %d", len(got), len(rows))
	}
}

func TestProjectGroupsConsecutiveToolCalls(t *testing.T) {
	rows := demoTurn(1, protocol.ToolCallRunning)
	got := Project(rows, DisplayCollapseToolCalls, true, nil)
	want := []string{"r:1", "r:2", "r:3", "g:4", "r:8"}
	if !reflect.DeepEqual(keys(got), want) {
		t.Fatalf("keys = %v, want %v", keys(got), want)
	}
	g := got[3]
	if g.Kind != EntryToolGroup || len(g.Calls) != 4 || g.Live {
		t.Fatalf("group = %+v", g)
	}
	if want := (Summary{EditedFiles: 1, Commands: 1, Searches: 1}); g.Summary != want {
		t.Fatalf("summary = %+v, want %+v", g.Summary, want)
	}
}

// The group a session works on is live from its first call to the reply or the end of the turn, whatever its calls say in between.
func TestProjectMarksTheGroupTheSessionWorksOn(t *testing.T) {
	stale := tool(2, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallRunning)
	thinking := thought(3)
	thinking.Item.Streaming = true
	done := tool(4, "Edit", protocol.ToolDetailEdit, "main.go", protocol.ToolCallCompleted)
	work := []protocol.TimelineRow{user(1, "fix it"), tool(2, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted), thought(3), done}
	unfinished := []protocol.TimelineRow{user(1, "fix it"), stale, thinking, done}
	with := func(rows []protocol.TimelineRow, more ...protocol.TimelineRow) []protocol.TimelineRow {
		return append(slices.Clone(rows), more...)
	}
	for _, tc := range []struct {
		name string
		rows []protocol.TimelineRow
		open bool
		live []string
	}{
		{"between two calls", work, true, []string{"g:2"}},
		{"during a call", with(work, tool(5, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallRunning)), true, []string{"g:2"}},
		{"after a reply", with(unfinished, reply(5, "Fixed.")), true, nil},
		{"after the turn", unfinished, false, nil},
		{"an earlier turn", with(unfinished, user(5, "again"), tool(6, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted), thought(7)), true, []string{"g:6"}},
	} {
		for _, display := range []Display{DisplayFull, DisplayCollapseToolCalls, DisplayCollapseTurns} {
			want := tc.live
			if display == DisplayFull {
				want = nil
			}
			var live []string
			for _, e := range Project(tc.rows, display, tc.open, nil) {
				if e.Live {
					live = append(live, e.Key)
				}
			}
			if !slices.Equal(live, want) {
				t.Errorf("%s, %s: live = %v, want %v", tc.name, display, live, want)
			}
		}
	}
}

func TestProjectCollapsesAnsweredTurns(t *testing.T) {
	rows := append(demoTurn(1, protocol.ToolCallCompleted), demoTurn(11, protocol.ToolCallCompleted)...)
	// The latest turn is still open, so only the first folds.
	got := Project(rows, DisplayCollapseTurns, true, nil)
	want := []string{"r:1", "t:1", "r:8", "r:11", "r:12", "r:13", "g:14", "r:18"}
	if !reflect.DeepEqual(keys(got), want) {
		t.Fatalf("open latest: keys = %v, want %v", keys(got), want)
	}
	if s := got[1].Summary; s.EditedFiles != 1 || s.Commands != 1 || s.Searches != 1 || s.Thoughts != 1 {
		t.Fatalf("turn summary = %+v", s)
	}

	got = Project(rows, DisplayCollapseTurns, false, nil)
	want = []string{"r:1", "t:1", "r:8", "r:11", "t:11", "r:18"}
	if !reflect.DeepEqual(keys(got), want) {
		t.Fatalf("closed: keys = %v, want %v", keys(got), want)
	}

	got = Project(rows, DisplayCollapseTurns, false, func(seq int64) bool { return seq == 11 })
	want = []string{"r:1", "t:1", "r:8", "r:11", "t:11", "r:12", "r:13", "r:14", "r:15", "r:16", "r:17", "r:18"}
	if !reflect.DeepEqual(keys(got), want) {
		t.Fatalf("expanded: keys = %v, want %v", keys(got), want)
	}
	if !got[4].Expanded || !got[5].Nested {
		t.Fatalf("expanded turn should open with nested rows: %+v %+v", got[4], got[5])
	}
}

func TestProjectLeavesTurnsWithoutWorkUnfolded(t *testing.T) {
	rows := []protocol.TimelineRow{user(1, "hi"), reply(2, "hello")}
	got := Project(rows, DisplayCollapseTurns, false, nil)
	if !reflect.DeepEqual(keys(got), []string{"r:1", "r:2"}) {
		t.Fatalf("keys = %v", keys(got))
	}
}

func TestProjectHidesPlanApprovalToolRows(t *testing.T) {
	rows := []protocol.TimelineRow{user(1, "plan"), tool(2, "ExitPlanMode", protocol.ToolDetailPlan, "", protocol.ToolCallCompleted), reply(3, "ok")}
	got := Project(rows, DisplayFull, false, nil)
	if !reflect.DeepEqual(keys(got), []string{"r:1", "r:3"}) {
		t.Fatalf("keys = %v", keys(got))
	}
}

func TestProjectSplitsGroupsAtTurnIDs(t *testing.T) {
	a := tool(1, "Read", protocol.ToolDetailRead, "a.go", protocol.ToolCallCompleted)
	a.Item.TurnID = "t1"
	b := tool(2, "Read", protocol.ToolDetailRead, "b.go", protocol.ToolCallCompleted)
	b.Item.TurnID = "t2"
	c := tool(3, "Read", protocol.ToolDetailRead, "c.go", protocol.ToolCallCompleted)
	c.Item.TurnID = "t2"
	got := Project([]protocol.TimelineRow{a, b, c}, DisplayCollapseToolCalls, false, nil)
	if !reflect.DeepEqual(keys(got), []string{"r:1", "g:2"}) {
		t.Fatalf("keys = %v", keys(got))
	}
	if got[1].Summary.ReadFiles != 2 {
		t.Fatalf("read files = %d", got[1].Summary.ReadFiles)
	}
}

func TestRecallWalksSentMessagesFromEmptyComposer(t *testing.T) {
	rows := []protocol.TimelineRow{user(1, "first"), reply(2, "ok"), user(3, "second"), user(4, "  ")}
	sent := func() []string { return SentMessages(rows) }
	var r Recall
	if _, ok := r.Key(true, "draft", sent); ok {
		t.Fatal("Up over a draft should stay with the input")
	}
	if _, ok := r.Key(false, "", sent); ok {
		t.Fatal("Down from an empty composer should stay with the input")
	}
	text, ok := r.Key(true, "", sent)
	if !ok || text != "second" {
		t.Fatalf("Up = %q %v, want second", text, ok)
	}
	text, ok = r.Key(true, text, sent)
	if !ok || text != "first" {
		t.Fatalf("Up again = %q %v, want first", text, ok)
	}
	if _, ok := r.Key(true, text, sent); ok {
		t.Fatal("Up past the oldest message should stay with the input")
	}
	text, ok = r.Key(false, "first", sent)
	if !ok || text != "second" {
		t.Fatalf("Down = %q %v, want second", text, ok)
	}
	text, ok = r.Key(false, text, sent)
	if !ok || text != "" {
		t.Fatalf("Down past the newest = %q %v, want empty", text, ok)
	}
	// Editing a recalled message hands the arrows back.
	text, _ = r.Key(true, "", sent)
	if _, ok := r.Key(true, text+"!", sent); ok {
		t.Fatal("an edited recall should stay with the input")
	}
}

// A file URL has a slash before a Windows drive that the path does not have.
func TestFileURLOfWindowsComputer(t *testing.T) {
	const root = `C:\work\demo`
	for href, want := range map[string]Link{
		"file:///C:/work/demo/README.md#L3":     {Kind: LinkFile, Path: "README.md", Place: Place{Line: 3}},
		"file:///c:/work/demo/my%20notes.md":    {Kind: LinkFile, Path: "my notes.md"},
		"file:///C:/other/a.go":                 {Kind: LinkFile, Path: "C:/other/a.go"},
		"file:///D%3A/other/with%20space.go#L2": {Kind: LinkFile, Path: "D:/other/with space.go", Place: Place{Line: 2}},
	} {
		if got := ClassifyLink(href, root); got != want {
			t.Errorf("ClassifyLink(%q) = %+v, want %+v", href, got, want)
		}
	}
}

func TestClassifyLink(t *testing.T) {
	root := "/work/demo"
	cases := []struct {
		href string
		want Link
	}{
		{"https://example.com/a", Link{Kind: LinkExternal, URL: "https://example.com/a"}},
		{"mailto:dev@example.com", Link{Kind: LinkExternal, URL: "mailto:dev@example.com"}},
		{"#heading", Link{}},
		{"", Link{}},
		{"main.go:12", Link{Kind: LinkFile, Path: "main.go", Place: Place{Line: 12}}},
		{"./pkg/a.go#L5-L9", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 5, EndLine: 9}}},
		{"pkg/a.go#L5C3-L9C2", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 5, Column: 3, EndLine: 9, EndColumn: 2}}},
		{"pkg/a.go:5:3-9:2", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 5, Column: 3, EndLine: 9, EndColumn: 2}}},
		{"pkg/a.go:9-5", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 9}}},
		{"/work/demo/pkg/my%20file.go", Link{Kind: LinkFile, Path: "pkg/my file.go"}},
		{"file:///work/demo/README.md#L3", Link{Kind: LinkFile, Path: "README.md", Place: Place{Line: 3}}},
		{"/etc/hosts", Link{Kind: LinkFile, Path: "/etc/hosts"}},
		{"/work/demo/../demo2/a.go", Link{Kind: LinkFile, Path: "/work/demo2/a.go"}},
		{"/work/demo2/a.go", Link{Kind: LinkFile, Path: "/work/demo2/a.go"}},
		{"/work/demo/pkg/../a.go", Link{Kind: LinkFile, Path: "a.go"}},
		{`C:\repo\main.go:4`, Link{Kind: LinkFile, Path: "C:/repo/main.go", Place: Place{Line: 4}}},
	}
	for _, c := range cases {
		if got := ClassifyLink(c.href, root); got != c.want {
			t.Errorf("ClassifyLink(%q) = %+v, want %+v", c.href, got, c.want)
		}
	}
}

func TestFileReference(t *testing.T) {
	cases := []struct {
		text, root string
		want       Link
		places     string
	}{
		{"/work/demo/pkg/a.go:12:4", "/work/demo", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 12, Column: 4}}, ":12:4"},
		{"pkg/a.go:12-20", "/work/demo", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 12, EndLine: 20}}, ":12-20"},
		{"pkg/a.go#L12-L20", "/work/demo", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 12, EndLine: 20}}, ":12-20"},
		{"pkg/a.go:1:2-3:4", "", Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 1, Column: 2, EndLine: 3, EndColumn: 4}}, ":1:2-3:4"},
		// Names are taken as they are: no percent-decoding, and only a line cuts a "#" off.
		{"100%25 #1.png", "/work/demo", Link{Kind: LinkFile, Path: "100%25 #1.png"}, ""},
		{`c:\Work\demo\pkg\a.go:7`, `C:\work\demo`, Link{Kind: LinkFile, Path: "pkg/a.go", Place: Place{Line: 7}}, ":7"},
		{"/etc/hosts:3", "/work/demo", Link{Kind: LinkFile, Path: "/etc/hosts", Place: Place{Line: 3}}, ":3"},
		{" ", "/work/demo", Link{}, ""},
	}
	for _, c := range cases {
		got := FileReference(c.text, c.root)
		if got != c.want {
			t.Errorf("FileReference(%q) = %+v, want %+v", c.text, got, c.want)
		}
		if got.Place.String() != c.places {
			t.Errorf("the place of %q reads %q, want %q", c.text, got.Place, c.places)
		}
	}
}

func TestClassifyDocumentLink(t *testing.T) {
	const root, doc = "/work/app", "docs/guide/intro.md"
	for href, want := range map[string]Link{
		"shot.png":                    {Kind: LinkFile, Path: "docs/guide/shot.png"},
		"./img/a%20b.png":             {Kind: LinkFile, Path: "docs/guide/img/a b.png"},
		"../../README.md#L12":         {Kind: LinkFile, Path: "README.md", Place: Place{Line: 12}},
		"/assets/logo.png":            {Kind: LinkFile, Path: "assets/logo.png"},
		"/work/app/assets/logo.png":   {Kind: LinkFile, Path: "assets/logo.png"},
		"../../../secret.txt":         {},
		"/../secret.txt":              {Kind: LinkFile, Path: "secret.txt"},
		"#usage":                      {},
		"https://example.com/a/b.png": {Kind: LinkExternal, URL: "https://example.com/a/b.png"},
	} {
		if got := ClassifyDocumentLink(href, doc, root); got != want {
			t.Errorf("ClassifyDocumentLink(%q) = %+v, want %+v", href, got, want)
		}
	}
}

func TestImageSource(t *testing.T) {
	if remote, _ := ImageSource("https://example.com/x.png", "/w"); remote == "" {
		t.Error("https image should load remotely")
	}
	if _, p := ImageSource("/w/docs/shot.png", "/w"); p != "docs/shot.png" {
		t.Errorf("workspace image path = %q", p)
	}
	if r, p := ImageSource("#x", "/w"); r != "" || p != "" {
		t.Error("anchor is no image")
	}
}

func TestClosingReply(t *testing.T) {
	writing := reply(4, "Half of")
	writing.Item.Streaming = true
	for name, c := range map[string]struct {
		rows []protocol.TimelineRow
		want int64
	}{
		"the last of a turn":  {[]protocol.TimelineRow{user(1, "go"), reply(2, "Looking."), reply(3, "Fixed.")}, 3},
		"before a thought":    {[]protocol.TimelineRow{user(1, "go"), reply(2, "Fixed."), thought(3)}, 2},
		"still being written": {[]protocol.TimelineRow{user(3, "go"), writing}, 0},
		"none in this turn":   {[]protocol.TimelineRow{user(1, "go"), reply(2, "Fixed."), user(3, "next")}, 0},
		"an empty one":        {[]protocol.TimelineRow{user(1, "go"), reply(2, " \n")}, 0},
	} {
		if got, ok := ClosingReply(c.rows); got.Sequence != c.want || ok != (c.want != 0) {
			t.Errorf("%s: row %d, %v", name, got.Sequence, ok)
		}
	}
}

func TestCurrentStepDoesNotRepeatPreviousTurn(t *testing.T) {
	rows := []protocol.TimelineRow{{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallRunning, ToolName: "shell", Detail: &protocol.ToolCallDetail{Command: "go test ./..."}}}}
	if CurrentStep(rows) != "shell · go test ./..." {
		t.Fatal("active command missing")
	}
	if CurrentStep(append(rows, user(2, "next"))) != "" {
		t.Fatal("leaked a previous turn's operation")
	}
}

func TestLatestStepStaysBetweenCalls(t *testing.T) {
	first := tool(1, "Read", protocol.ToolDetailRead, "a.go", protocol.ToolCallCompleted)
	second := tool(2, "Read", protocol.ToolDetailRead, "b.go", protocol.ToolCallCompleted)
	if got := LatestStep([]protocol.TimelineRow{first, second, thought(3)}); got != "Read · b.go" {
		t.Fatalf("between calls = %q", got)
	}
	first.Item.ToolStatus = protocol.ToolCallRunning
	if got := LatestStep([]protocol.TimelineRow{first, second}); got != "Read · a.go" {
		t.Fatalf("with a call running = %q", got)
	}
	if got := LatestStep([]protocol.TimelineRow{thought(1)}); got != "" {
		t.Fatalf("without a call = %q", got)
	}
}

func TestProjectPreservesPinnedLogOnCompletion(t *testing.T) {
	rows := demoTurn(1, protocol.ToolCallCompleted)
	for _, key := range []string{"r:4", "g:4"} {
		for _, running := range []bool{true, false} {
			items := ProjectReading(rows, DisplayCollapseTurns, running, func(seq int64) bool { return seq == 1 }, func(k string) bool { return k == key }, nil)
			found := false
			for _, item := range items {
				if item.Key == key && !item.Nested {
					found = true
				}
			}
			if !found {
				t.Fatalf("lost %s in %v", key, keys(items))
			}
		}
	}
}

// replyMarks says, by the sequence of each reply, which ends of its turn it is.
func replyMarks(entries []Entry) map[int64]string {
	out := map[int64]string{}
	for _, e := range entries {
		if !isReply(e) {
			continue
		}
		mark := ""
		if e.FirstReply {
			mark += "first"
		}
		if e.LastReply {
			mark += "last"
		}
		out[e.Row.Sequence] = mark
	}
	return out
}

func TestProjectMarksTheEndsOfATurnsReplies(t *testing.T) {
	rows := []protocol.TimelineRow{
		user(1, "go"), reply(2, "looking"), tool(3, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted), reply(4, "still"), reply(5, "done"),
		tool(6, "session_finished", protocol.ToolDetailSubAgent, "", protocol.ToolCallCompleted), reply(7, "thanks"),
	}
	want := map[int64]string{2: "first", 4: "", 5: "last", 7: "firstlast"}
	for _, display := range []Display{DisplayFull, DisplayCollapseToolCalls} {
		if got := replyMarks(Project(rows, display, false, nil)); !reflect.DeepEqual(got, want) {
			t.Errorf("display %v: %v, want %v", display, got, want)
		}
	}
	// A folded turn shows its last reply only, which then carries both.
	want = map[int64]string{5: "firstlast", 7: "firstlast"}
	if got := replyMarks(Project(rows, DisplayCollapseTurns, false, nil)); !reflect.DeepEqual(got, want) {
		t.Errorf("folded: %v, want %v", got, want)
	}
}

func TestEventOf(t *testing.T) {
	row := func(name, text string) protocol.TimelineRow {
		return protocol.TimelineRow{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "kaji-session-message:1", ToolName: name, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent, SubAgentID: "a1", Description: "Check links", Output: text}}}
	}
	for _, c := range []struct{ name, text, preview string }{
		{"session_finished", "Session a1 (Check links) finished.\n\n<session-response>\nAll good\n</session-response>", ""},
		{"session_errored", "Session a1 (Check links) errored.\n\nError: no network", "no network"},
		{"session_errored", "Session a1 (Check links) was canceled.\n\n<session-response>\nHalf way\n</session-response>", "Half way"},
		{"session_errored", "Session a1 (Check links) errored.", ""},
		{"session_question", "Session a1 (Check links) asks you:\n\nWhich branch?\n\nIt has ended its turn", "Which branch?"},
		{"session_message", "Session smith is here", "Session smith is here"},
	} {
		e, ok := EventOf(row(c.name, c.text))
		if !ok || e.Source != "Check links" || e.Preview != c.preview {
			t.Errorf("%s %q: %+v, %v, want the preview %q", c.name, c.text, e, ok, c.preview)
		}
	}
	if _, ok := EventOf(tool(1, "session_message", protocol.ToolDetailSubAgent, "", protocol.ToolCallCompleted)); ok {
		t.Error("a tool call of the session's own is an event")
	}
}

func TestHeldTurnsKeepTheirRows(t *testing.T) {
	rows := slices.Concat(demoTurn(1, protocol.ToolCallCompleted), demoTurn(11, protocol.ToolCallCompleted), demoTurn(21, protocol.ToolCallCompleted))
	from := func(first int64) func(int64, int64) bool { return func(_, last int64) bool { return last >= first } }
	got := keys(ProjectReading(rows, DisplayCollapseTurns, false, nil, nil, from(18)))
	want := slices.Concat([]string{"r:1", "t:1", "r:8"}, keys(Project(rows[8:], DisplayCollapseToolCalls, false, nil)))
	if !slices.Equal(got, want) {
		t.Fatalf("held from the second turn = %v, want %v", got, want)
	}
	if got, want := keys(ProjectReading(rows, DisplayCollapseTurns, false, nil, nil, from(29))), keys(Project(rows, DisplayCollapseTurns, false, nil)); !slices.Equal(got, want) {
		t.Fatalf("nothing held = %v, want %v", got, want)
	}
}

func TestLastSequence(t *testing.T) {
	rows := demoTurn(1, protocol.ToolCallCompleted)
	if got := LastSequence(Project(rows, DisplayCollapseTurns, false, nil)); got != 8 {
		t.Fatalf("last sequence of a folded turn = %d, want 8", got)
	}
	// The run of tool calls at the end is one entry.
	if got := LastSequence(Project(rows[:7], DisplayCollapseTurns, true, nil)); got != 7 {
		t.Fatalf("last sequence of a group = %d, want 7", got)
	}
	if got := LastSequence(nil); got != 0 {
		t.Fatalf("last sequence of nothing = %d", got)
	}
}

func TestUnreadEntry(t *testing.T) {
	rows := slices.Concat(demoTurn(1, protocol.ToolCallCompleted), demoTurn(11, protocol.ToolCallCompleted), demoTurn(21, protocol.ToolCallCompleted))
	folded := Project(rows, DisplayCollapseTurns, false, nil)
	full := Project(rows, DisplayFull, false, nil)
	for name, c := range map[string]struct {
		entries      []Entry
		read, opened int64
		want         string
	}{
		"nothing new":                         {folded, 28, 28, ""},
		"a turn after the user's own message": {folded, 8, 18, "t:11"},
		"the turn whose prompt was read":      {folded, 11, 18, "t:11"},
		"half of the work was read":           {folded, 14, 18, "r:18"},
		"half of the work, row by row":        {full, 14, 18, "r:15"},
		"several turns":                       {folded, 8, 28, "t:11"},
		"only a message of the user's own":    {folded, 8, 11, ""},
		"what arrives while reading":          {folded, 18, 18, ""},
		"the rest of a summary while reading": {folded, 13, 14, ""},
	} {
		if got := UnreadEntry(c.entries, c.read, c.opened); got != c.want {
			t.Errorf("%s: the unread part opens at %q, want %q", name, got, c.want)
		}
	}
}

// Failed counts calls, not files, and a call the user canceled did not fail.
func TestSummarizeCountsFailedCalls(t *testing.T) {
	exit := func(r protocol.TimelineRow, code int) protocol.TimelineRow {
		r.Item.Detail.ExitCode = &code
		return r
	}
	shell := func(status protocol.ToolCallStatus) protocol.TimelineRow {
		return tool(1, "Bash", protocol.ToolDetailShell, "", status)
	}
	edit := func(status protocol.ToolCallStatus) protocol.TimelineRow {
		return tool(1, "Edit", protocol.ToolDetailEdit, "main.go", status)
	}
	for _, tc := range []struct {
		name  string
		calls []protocol.TimelineRow
		want  Summary
	}{
		{"all fine", []protocol.TimelineRow{exit(shell(protocol.ToolCallCompleted), 0), thought(2), edit(protocol.ToolCallCompleted)}, Summary{Thoughts: 1, Commands: 1, EditedFiles: 1}},
		{"some failed", []protocol.TimelineRow{shell(protocol.ToolCallFailed), thought(2), edit(protocol.ToolCallFailed), edit(protocol.ToolCallFailed), edit(protocol.ToolCallCompleted)}, Summary{Thoughts: 1, Commands: 1, EditedFiles: 1, Failed: 3}},
		{"exit code alone", []protocol.TimelineRow{exit(shell(protocol.ToolCallCompleted), 2)}, Summary{Commands: 1, Failed: 1}},
		{"canceled", []protocol.TimelineRow{exit(shell(protocol.ToolCallCanceled), 130), shell(protocol.ToolCallRunning), shell(protocol.ToolCallWaiting)}, Summary{Commands: 3}},
	} {
		if got := Summarize(tc.calls); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if (Summary{Thoughts: 1, Failed: 1}).HasWork() {
		t.Error("a failure counts as work of its own")
	}
}

// The note that a turn was cut short closes it: it shows whether the turn has a reply or not, and the reply above it keeps its actions.
func TestProjectKeepsTheNoteOfATurnCutShort(t *testing.T) {
	note := func(seq int64) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedStopped}}
	}
	run := func(seq int64) protocol.TimelineRow {
		return tool(seq, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCanceled)
	}
	for _, tc := range []struct {
		name string
		rows []protocol.TimelineRow
		want []string
	}{
		{"after a reply", []protocol.TimelineRow{user(1, "fix it"), run(2), reply(3, "Halfway."), note(4)}, []string{"r:1", "t:1", "r:3", "r:4"}},
		{"after a command that follows a reply", []protocol.TimelineRow{user(1, "fix it"), run(2), reply(3, "Halfway."), run(4), note(5)}, []string{"r:1", "t:1", "r:3", "r:4", "r:5"}},
		{"without a reply", []protocol.TimelineRow{user(1, "fix it"), run(2), note(3)}, []string{"r:1", "r:2", "r:3"}},
		{"before a late reply", []protocol.TimelineRow{user(1, "fix it"), run(2), note(3), reply(4, "Halfway.")}, []string{"r:1", "t:1", "r:3", "r:4"}},
	} {
		got := Project(tc.rows, DisplayCollapseTurns, false, nil)
		if !slices.Equal(keys(got), tc.want) {
			t.Errorf("%s: keys = %v, want %v", tc.name, keys(got), tc.want)
		}
		for _, e := range got {
			if isReply(e) && (!e.FirstReply || !e.LastReply) {
				t.Errorf("%s: the reply lost its speaker or its actions", tc.name)
			}
		}
	}
}
