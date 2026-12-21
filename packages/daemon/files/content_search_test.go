//go:build !js

package files

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func contentSearch(t *testing.T, root string, req protocol.FileContentSearchRequest) protocol.FileContentSearchResponse {
	t.Helper()
	res, err := NewService().ContentSearch(context.Background(), root, req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func matchLines(res protocol.FileContentSearchResponse) []string {
	out := make([]string, len(res.Matches))
	for i, m := range res.Matches {
		out[i] = m.Path + ":" + strconv.Itoa(m.Line)
	}
	return out
}

func TestContentSearchLiteralCaseAndWholeWord(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "func Greet() {}\nfunc greeting() {}\nx := greet\n")
	writeFile(t, filepath.Join(root, "sub", "b.txt"), "GREET.call(1+1)\n")

	res := contentSearch(t, root, protocol.FileContentSearchRequest{Query: "greet"})
	if got := strings.Join(matchLines(res), " "); got != "a.go:1 a.go:2 a.go:3 sub/b.txt:1" {
		t.Fatalf("insensitive matches = %s", got)
	}
	if r := res.Matches[0].Ranges; len(r) != 1 || res.Matches[0].Text[r[0][0]:r[0][1]] != "Greet" {
		t.Fatalf("ranges = %v in %q", r, res.Matches[0].Text)
	}

	res = contentSearch(t, root, protocol.FileContentSearchRequest{Query: "greet", CaseSensitive: true})
	if got := strings.Join(matchLines(res), " "); got != "a.go:2 a.go:3" {
		t.Fatalf("case-sensitive matches = %s", got)
	}

	res = contentSearch(t, root, protocol.FileContentSearchRequest{Query: "greet", WholeWord: true})
	if got := strings.Join(matchLines(res), " "); got != "a.go:1 a.go:3 sub/b.txt:1" {
		t.Fatalf("whole-word matches = %s", got)
	}

	// Regular expression metacharacters are literal unless Regex is set.
	res = contentSearch(t, root, protocol.FileContentSearchRequest{Query: "1+1"})
	if got := strings.Join(matchLines(res), " "); got != "sub/b.txt:1" {
		t.Fatalf("literal metacharacters = %s", got)
	}
}

func TestContentSearchRegexAndFallback(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\r\n\r\nfunc main() {}\r\nfunc helper(a int) {}\r\n")

	// Anchors match per line, also in a file that does not start with the match.
	res := contentSearch(t, root, protocol.FileContentSearchRequest{Query: `^func \w+\(`, Regex: true})
	if got := strings.Join(matchLines(res), " "); got != "main.go:3 main.go:4" || res.RegexError != "" {
		t.Fatalf("regex matches = %s (%q)", got, res.RegexError)
	}
	if m := res.Matches[1]; m.Text != "func helper(a int) {}" || m.Ranges[0] != [2]int{0, 12} {
		t.Fatalf("regex match = %+v", m)
	}

	// An invalid expression is searched as the literal text and says why.
	res = contentSearch(t, root, protocol.FileContentSearchRequest{Query: "helper(", Regex: true})
	if got := strings.Join(matchLines(res), " "); got != "main.go:4" || res.RegexError == "" {
		t.Fatalf("fallback matches = %s (%q)", got, res.RegexError)
	}

	// Empty matches are not results.
	res = contentSearch(t, root, protocol.FileContentSearchRequest{Query: "z*", Regex: true})
	if len(res.Matches) != 0 {
		t.Fatalf("empty-width matches = %v", matchLines(res))
	}
}

func TestContentSearchTruncatesAtLimit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), strings.Repeat("todo\n", 5))
	writeFile(t, filepath.Join(root, "b.txt"), "todo\n")

	res := contentSearch(t, root, protocol.FileContentSearchRequest{Query: "todo", Limit: 3})
	if len(res.Matches) != 3 || !res.Truncated {
		t.Fatalf("limit 3 = %d matches, truncated %v", len(res.Matches), res.Truncated)
	}
	res = contentSearch(t, root, protocol.FileContentSearchRequest{Query: "todo", Limit: 6})
	if len(res.Matches) != 6 || res.Truncated {
		t.Fatalf("limit 6 = %d matches, truncated %v", len(res.Matches), res.Truncated)
	}
}

func TestContentSearchSkipsIgnoredBinaryAndLargeFiles(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	writeFile(t, filepath.Join(root, ".gitignore"), "generated/\n*.log\n")
	writeFile(t, filepath.Join(root, "kept.txt"), "needle\n")
	writeFile(t, filepath.Join(root, "generated", "out.txt"), "needle\n")
	writeFile(t, filepath.Join(root, "debug.log"), "needle\n")
	writeFile(t, filepath.Join(root, "node_modules", "pkg", "index.js"), "needle\n")
	writeFile(t, filepath.Join(root, "blob.bin"), "needle\x00\n")
	writeFile(t, filepath.Join(root, "big.txt"), "needle\n"+strings.Repeat("x", contentSearchMaxFileSize))

	res := contentSearch(t, root, protocol.FileContentSearchRequest{Query: "needle"})
	if got := strings.Join(matchLines(res), " "); got != "kept.txt:1" {
		t.Fatalf("matches = %s", got)
	}
}

func TestContentSearchCutsLongLinesAroundTheMatch(t *testing.T) {
	root := t.TempDir()
	line := strings.Repeat("é", 1000) + "needle" + strings.Repeat("b", 1000)
	writeFile(t, filepath.Join(root, "long.txt"), "😀 needle\n"+line+"\n")

	res := contentSearch(t, root, protocol.FileContentSearchRequest{Query: "needle"})
	if len(res.Matches) != 2 {
		t.Fatalf("matches = %v", matchLines(res))
	}
	// The emoji is two UTF-16 units, so the match starts at column 3.
	if res.Matches[0].Column != 3 {
		t.Fatalf("column = %d", res.Matches[0].Column)
	}
	m := res.Matches[1]
	if m.Column != 1000 {
		t.Fatalf("long line column = %d", m.Column)
	}
	text := []rune(m.Text)
	if len(text) != contentSearchMaxLineRunes+2 || text[0] != '…' || text[len(text)-1] != '…' {
		t.Fatalf("cut text has %d runes: %q…", len(text), string(text[:10]))
	}
	if len(m.Ranges) != 1 || m.Text[m.Ranges[0][0]:m.Ranges[0][1]] != "needle" {
		t.Fatalf("ranges = %v", m.Ranges)
	}
	if lead := []rune(m.Text[:m.Ranges[0][0]]); len(lead) != contentSearchLeadRunes+1 {
		t.Fatalf("lead = %d runes", len(lead))
	}
}

func TestContentSearchHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "needle\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewService().ContentSearch(ctx, root, protocol.FileContentSearchRequest{Query: "needle"}); err == nil {
		t.Fatal("cancelled search returned no error")
	}
	if _, err := NewService().ContentSearch(context.Background(), "", protocol.FileContentSearchRequest{Query: "needle"}); err == nil {
		t.Fatal("search without a directory returned no error")
	}
}
