//go:build !js

package files

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func setupBenchFilesRepo(b *testing.B, numFiles int) string {
	b.Helper()
	root := b.TempDir()
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored_out/\n*.tmp\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	// Populate ignored directories to verify pruning & gitignore handling.
	for i := range 50 {
		p := filepath.Join(root, "node_modules", fmt.Sprintf("pkg%02d", i), "index.js")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("export const NeedleToken = 1;\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 30 {
		p := filepath.Join(root, "ignored_out", fmt.Sprintf("gen%02d.txt", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("NeedleToken ignored\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}

	filler := strings.Repeat("const sampleLineOfSourceCode = \"hello world benchmark payload\";\n", 120) // ~8 KB
	for i := range numFiles {
		dir := filepath.Join(root, fmt.Sprintf("packages/service%02d/internal/mod%02d", i%10, (i/10)%10))
		name := fmt.Sprintf("handler_%04d.go", i)
		if i%3 == 0 {
			name = fmt.Sprintf("component_%04d.tsx", i)
		}
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		content := filler
		if i%25 == 0 {
			content = filler[:len(filler)/2] + "func TargetNeedleHandler(ctx context.Context) error { return nil }\n" + filler[len(filler)/2:]
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

func BenchmarkSearchWorkspace(b *testing.B) {
	root := setupBenchFilesRepo(b, 1000)
	svc := NewService()
	b.ResetTimer()
	for b.Loop() {
		res, err := svc.Search(root, "handler_05", 50)
		if err != nil || len(res) == 0 {
			b.Fatalf("res=%d err=%v", len(res), err)
		}
	}
}

func BenchmarkSearchWorkspaceBroadQuery(b *testing.B) {
	root := setupBenchFilesRepo(b, 1000)
	svc := NewService()
	b.ResetTimer()
	for b.Loop() {
		res, err := svc.Search(root, "a", 50)
		if err != nil || len(res) != 50 {
			b.Fatalf("res=%d err=%v", len(res), err)
		}
	}
}

func BenchmarkSearchWorkspace_Repeated(b *testing.B) {
	root := setupBenchFilesRepo(b, 1000)
	svc := NewService()
	queries := []string{"h", "ha", "han", "hand", "handl", "handler_05"}
	// Warm the workspace walk cache once.
	if _, err := svc.Search(root, "h", 50); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	i := 0
	for b.Loop() {
		q := queries[i%len(queries)]
		i++
		res, err := svc.Search(root, q, 50)
		if err != nil || len(res) == 0 {
			b.Fatalf("q=%q res=%d err=%v", q, len(res), err)
		}
	}
}

func TestSearchCacheInvalidatesImmediately(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	writeFile(t, filepath.Join(root, ".gitignore"), "ignored_dir/\n")
	writeFile(t, filepath.Join(root, "pkg/alpha.go"), "package pkg\n")

	svc := NewService()
	hasPath := func(entries []protocol.FileEntry, target string) bool {
		for _, e := range entries {
			if e.Path == target {
				return true
			}
		}
		return false
	}

	// Prime cache.
	res, err := svc.Search(root, "alpha", 20)
	if err != nil || !hasPath(res, "pkg/alpha.go") {
		t.Fatalf("initial search = %+v, err=%v", res, err)
	}

	// 1. Adding a new file must be immediately visible.
	writeFile(t, filepath.Join(root, "pkg/brand_new_file.go"), "package pkg\n")
	res, err = svc.Search(root, "brand_new_file", 20)
	if err != nil || !hasPath(res, "pkg/brand_new_file.go") {
		t.Fatalf("after add search = %+v, err=%v", res, err)
	}

	// 2. Adding a new subdirectory + file must be immediately visible.
	writeFile(t, filepath.Join(root, "pkg/sub/nested_item.go"), "package sub\n")
	res, err = svc.Search(root, "nested_item", 20)
	if err != nil || !hasPath(res, "pkg/sub/nested_item.go") {
		t.Fatalf("after subdir add search = %+v, err=%v", res, err)
	}

	// 3. Removing a file must immediately hide it.
	if err := os.Remove(filepath.Join(root, "pkg/brand_new_file.go")); err != nil {
		t.Fatal(err)
	}
	res, err = svc.Search(root, "brand_new_file", 20)
	if err != nil || hasPath(res, "pkg/brand_new_file.go") {
		t.Fatalf("after remove search still found file: %+v, err=%v", res, err)
	}

	// 4. Editing .gitignore in-place must immediately hide newly ignored files.
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored_dir/\n*.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = svc.Search(root, "alpha", 20)
	if err != nil || hasPath(res, "pkg/alpha.go") {
		t.Fatalf("after gitignore edit search still found ignored file: %+v, err=%v", res, err)
	}

	// 5. Removing pattern from .gitignore must immediately restore visibility.
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored_dir/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = svc.Search(root, "alpha", 20)
	if err != nil || !hasPath(res, "pkg/alpha.go") {
		t.Fatalf("after gitignore restore search missed file: %+v, err=%v", res, err)
	}
}

func BenchmarkContentSearchLiteralInsensitive(b *testing.B) {
	root := setupBenchFilesRepo(b, 500)
	svc := NewService()
	ctx := context.Background()
	req := protocol.FileContentSearchRequest{Query: "targetneedlehandler", Limit: 500}
	b.ResetTimer()
	for b.Loop() {
		res, err := svc.ContentSearch(ctx, root, req)
		if err != nil || len(res.Matches) != 20 {
			b.Fatalf("matches=%d err=%v", len(res.Matches), err)
		}
	}
}

func BenchmarkContentSearchLiteralCaseSensitive(b *testing.B) {
	root := setupBenchFilesRepo(b, 500)
	svc := NewService()
	ctx := context.Background()
	req := protocol.FileContentSearchRequest{Query: "TargetNeedleHandler", CaseSensitive: true, Limit: 500}
	b.ResetTimer()
	for b.Loop() {
		res, err := svc.ContentSearch(ctx, root, req)
		if err != nil || len(res.Matches) != 20 {
			b.Fatalf("matches=%d err=%v", len(res.Matches), err)
		}
	}
}

func BenchmarkContentSearchWholeWord(b *testing.B) {
	root := setupBenchFilesRepo(b, 500)
	svc := NewService()
	ctx := context.Background()
	req := protocol.FileContentSearchRequest{Query: "TargetNeedleHandler", WholeWord: true, Limit: 500}
	b.ResetTimer()
	for b.Loop() {
		res, err := svc.ContentSearch(ctx, root, req)
		if err != nil || len(res.Matches) != 20 {
			b.Fatalf("matches=%d err=%v", len(res.Matches), err)
		}
	}
}

func BenchmarkContentSearchRegex(b *testing.B) {
	root := setupBenchFilesRepo(b, 500)
	svc := NewService()
	ctx := context.Background()
	req := protocol.FileContentSearchRequest{Query: `^func Target\w+\(`, Regex: true, Limit: 500}
	b.ResetTimer()
	for b.Loop() {
		res, err := svc.ContentSearch(ctx, root, req)
		if err != nil || len(res.Matches) != 20 {
			b.Fatalf("matches=%d err=%v", len(res.Matches), err)
		}
	}
}

func BenchmarkListColdGitStatus(b *testing.B) {
	root := b.TempDir()
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("git init: %v\n%s", err, out)
	}
	for i := range 100 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file_%03d.go", i)), []byte("package p\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		svc := NewService()
		entries, err := svc.List(root, "")
		if err != nil || len(entries) != 100 {
			b.Fatalf("entries=%d err=%v", len(entries), err)
		}
	}
}

func TestContentSearchFastLiteralMatchesRegexParity(t *testing.T) {
	root := t.TempDir()
	// Include ASCII, non-ASCII, Kelvin sign (U+212A folds to 'k'), long s (U+017F folds to 's'),
	// whole-word punctuation, and multiple matches per line.
	writeFile(t, filepath.Join(root, "unicode.txt"), "temp=300\u212A and \u017Fample and foo_bar foo bar+baz\n")
	writeFile(t, filepath.Join(root, "ascii.go"), "alpha Alpha ALPHA beta_alpha alpha1\n1+1 and 1+1\n")

	svc := NewService()
	cases := []protocol.FileContentSearchRequest{
		{Query: "k"},
		{Query: "sample"},
		{Query: "alpha", WholeWord: true},
		{Query: "Alpha", CaseSensitive: true, WholeWord: true},
		{Query: "1+1", WholeWord: true},
		{Query: "bar+baz", WholeWord: true},
	}
	for _, req := range cases {
		res, err := svc.ContentSearch(context.Background(), root, req)
		if err != nil {
			t.Fatalf("req %+v: %v", req, err)
		}
		// Compare against pure RE2 reference on the same files.
		re, _ := contentSearchPattern(req.Query, req.CaseSensitive, req.WholeWord, false)
		for _, m := range res.Matches {
			if !re.MatchString(m.Text) {
				t.Fatalf("req %+v matched %q which RE2 rejects", req, m.Text)
			}
		}
		if req.Query == "k" && len(res.Matches) != 1 {
			t.Fatalf("expected Kelvin sign fold match for 'k', got %+v", res.Matches)
		}
		if req.Query == "sample" && len(res.Matches) != 1 {
			t.Fatalf("expected long-s fold match for 'sample', got %+v", res.Matches)
		}
		if req.Query == "alpha" && (len(res.Matches) != 1 || len(res.Matches[0].Ranges) != 3) {
			t.Fatalf("expected 3 whole-word alpha matches, got %+v", res.Matches)
		}
		if req.Query == "1+1" && (len(res.Matches) != 1 || len(res.Matches[0].Ranges) != 2) {
			t.Fatalf("expected 2 whole-word 1+1 matches, got %+v", res.Matches)
		}
	}
}

func TestContentSearchRegexPrefilterParity(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "crlf.go"), "package p\r\nfunc TargetAlpha(x int) {}\r\nfunc Other() {}\r\n")
	writeFile(t, filepath.Join(root, "multi.txt"), "foo bar\nbaz targetBeta(1)\nqux\n")
	writeFile(t, filepath.Join(root, "badutf8.txt"), "prefix \xff\xfe TargetGamma(2)\n")

	svc := NewService()
	cases := []protocol.FileContentSearchRequest{
		{Query: `^func Target\w+\(`, Regex: true},
		{Query: `^func Target\w+\(`, Regex: true, CaseSensitive: true},
		{Query: `Target\w+\(\d+\)$`, Regex: true},
		{Query: `(TargetAlpha|targetBeta)`, Regex: true},
		{Query: `TargetGamma\(2\)`, Regex: true},
		{Query: `(?i)other\(\)`, Regex: true},
	}
	for _, req := range cases {
		got, err := svc.ContentSearch(context.Background(), root, req)
		if err != nil {
			t.Fatalf("req %+v: %v", req, err)
		}
		if len(got.Matches) == 0 {
			t.Fatalf("req %+v: expected matches, got none", req)
		}
		re, _ := contentSearchPattern(req.Query, req.CaseSensitive, req.WholeWord, req.Regex)
		for _, m := range got.Matches {
			if !re.MatchString(m.Text) {
				t.Fatalf("req %+v matched %q which RE2 rejects", req, m.Text)
			}
		}
	}
}

func BenchmarkListWarmGitStatus(b *testing.B) {
	root := b.TempDir()
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("git init: %v\n%s", err, out)
	}
	for i := range 100 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("File_%03d.go", i)), []byte("package p\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	svc := NewService()
	if _, err := svc.List(root, ""); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		entries, err := svc.List(root, "")
		if err != nil || len(entries) != 100 {
			b.Fatalf("entries=%d err=%v", len(entries), err)
		}
	}
}

func TestRankCachedEntryParity(t *testing.T) {
	paths := []string{
		"handler.go",
		"foo/bar_baz/bar/qux.go",
		"packages/service05/internal/mod02/handler_0500.go",
		"packages/web/src/components/Button.tsx",
		"a/b/c/d/e",
		"my_bar_dir/sub/my_bar.go",
	}
	queries := []string{"handler", "bar", "mod02/handler", "btn", "xyz", "a", "go", "b/c"}
	for _, q := range queries {
		qHasSlash := strings.IndexByte(q, '/') >= 0
		for _, p := range paths {
			lower := asciiLowerString(p)
			baseStart := 0
			depth := 1
			for i := 0; i < len(lower); i++ {
				if lower[i] == '/' {
					depth++
					baseStart = i + 1
				}
			}
			item := cachedWalkEntry{rel: p, lowerRel: lower, baseStart: baseStart, depth: depth, baseMask: stringCharMask(lower[baseStart:])}
			want, wantOK := rankPathLower(q, lower)
			got, gotOK := rankCachedEntry(q, qHasSlash, stringCharMask(q), &item, false, rankedEntry{})
			if gotOK != wantOK || (wantOK && got != want) {
				t.Fatalf("q=%q path=%q: got (%+v,%v) want (%+v,%v)", q, p, got, gotOK, want, wantOK)
			}
		}
	}
}

func TestListDirEntriesParity(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	writeFile(t, filepath.Join(root, "b.go"), "package p\n")
	writeFile(t, filepath.Join(root, "A.go"), "package p\n")
	writeFile(t, filepath.Join(root, "only/nested/leaf.go"), "package p\n")
	writeFile(t, filepath.Join(root, "node_modules/pkg/index.js"), "export {}\n")
	writeFile(t, filepath.Join(root, "multi/one.go"), "package p\n")
	writeFile(t, filepath.Join(root, "multi/two.go"), "package p\n")

	svc := NewService()
	entries, err := svc.List(root, "")
	if err != nil {
		t.Fatal(err)
	}
	// Expect dirs first (multi, only/nested), then files case-insensitively (A.go, b.go), hiding .git and node_modules.
	want := []struct {
		name  string
		path  string
		isDir bool
		state string
	}{
		{"multi", "multi", true, "?"},
		{"only/nested", "only/nested", true, "?"},
		{"A.go", "A.go", false, "?"},
		{"b.go", "b.go", false, "?"},
	}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries: %+v", len(entries), entries)
	}
	for i, w := range want {
		e := entries[i]
		if e.Name != w.name || e.Path != w.path || e.IsDir != w.isDir || e.GitState != w.state {
			t.Fatalf("entry[%d] = %+v, want %+v", i, e, w)
		}
	}
}

func TestSearchCacheNestedRepoAncestorIgnore(t *testing.T) {
	repo := t.TempDir()
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	sub := filepath.Join(repo, "sub")
	writeFile(t, filepath.Join(repo, ".gitignore"), "")
	writeFile(t, filepath.Join(sub, "visible.go"), "package sub\n")

	svc := NewService()
	res, err := svc.Search(sub, "visible", 20)
	if err != nil || len(res) != 1 || res[0].Path != "visible.go" {
		t.Fatalf("initial search = %+v err=%v", res, err)
	}
	// Updating repo root's .gitignore must immediately invalidate the subdir's cached walk.
	writeFile(t, filepath.Join(repo, ".gitignore"), "*.go\n")
	res, err = svc.Search(sub, "visible", 20)
	if err != nil || len(res) != 0 {
		t.Fatalf("after parent .gitignore edit = %+v err=%v", res, err)
	}
}
