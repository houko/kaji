//go:build !js

package workspace

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/delimited"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
			total += len(ExtractFileLinkTokens(m))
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
		doc := PlainDocument(text)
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

// BenchmarkBrowserConsoleMerge200 measures merging page console lines with user eval lines and flattening words.
func BenchmarkBrowserConsoleMerge200(b *testing.B) {
	page := make([]ConsoleLine, 200)
	for i := range page {
		page[i] = ConsoleLine{
			key:   fmt.Sprintf("page-%d", i+1),
			Text:  fmt.Sprintf("console message line %d (http://localhost:3000/app.js:%d)", i, i+10),
			level: "log",
			At:    float64(1000 + i*10),
		}
	}
	own := make([]ConsoleLine, 20)
	for i := range own {
		own[i] = ConsoleLine{
			key:  fmt.Sprintf("own-%d", i+1),
			Text: fmt.Sprintf("> expr %d", i),
			At:   float64(1005 + i*100),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		var merged []ConsoleLine
		if i%2 == 0 {
			merged = MergeConsole(nil, page)
		} else {
			merged = MergeConsole(own, page)
		}
		if len(merged) == 0 {
			b.Fatal("expected merged lines")
		}
		if i%8 == 0 {
			_ = ConsoleWords(merged)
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
		doc := PlainDocument(text)
		if len(doc.Blocks) != 1 {
			t.Fatalf("plainDocument(%q): got %d blocks", text, len(doc.Blocks))
		}
	}
	doc := PlainDocument("one\n\ntwo\n")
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
		{RawInput: map[string]any{"q": "go"}},
	}
	for i, d := range cases {
		if got, want := hasToolOutput(d), reviewdata.ToolOutput(d) != ""; got != want {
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
		got := ExtractFileLinkTokens(tc.text)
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
		if got := IsASCIIString(s); got != want {
			t.Errorf("isASCIIString(%q) = %v, want %v", s, got, want)
		}
	}
}
