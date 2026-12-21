package state

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// renderTree prints a tree one row per line, indented by depth, as "name +a -d [status]".
func renderTree(nodes []*DiffTreeNode) string {
	var b strings.Builder
	var walk func(ns []*DiffTreeNode, depth int)
	walk = func(ns []*DiffTreeNode, depth int) {
		for _, n := range ns {
			b.WriteString(strings.Repeat("  ", depth))
			if n.Dir {
				fmt.Fprintf(&b, "%s/ +%d -%d (%s)\n", n.Name, n.Additions, n.Deletions, n.Key)
			} else {
				fmt.Fprintf(&b, "%s +%d -%d %s (%s)\n", n.Name, n.Additions, n.Deletions, n.Status, n.Key)
			}
			walk(n.Children, depth+1)
		}
	}
	walk(nodes, 0)
	return b.String()
}

func TestBuildDiffTreeCompactsSortsAndCounts(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "README.md", Status: "modified", Additions: 1, Deletions: 1},
		{Path: "internal/ui/workspace/diff_pane.go", Status: "modified", Additions: 10, Deletions: 4},
		{Path: "internal/ui/workspace/diff_files.go", Status: "added", Additions: 200},
		{Path: "a.go", Status: "deleted", Deletions: 3},
		{Path: "pkg/daemon/git/snapshot.go", Status: "added", Additions: 50},
		{Path: "pkg/protocol/timeline.go", Status: "modified", Additions: 2, Deletions: 1},
		{Path: "Zeta/x.txt", Status: "untracked", Additions: 1},
	}
	got := renderTree(BuildDiffTree(files))
	want := `internal/ui/workspace/ +210 -4 (d:internal/ui/workspace)
  diff_files.go +200 -0 added (f:internal/ui/workspace/diff_files.go)
  diff_pane.go +10 -4 modified (f:internal/ui/workspace/diff_pane.go)
pkg/ +52 -1 (d:pkg)
  daemon/git/ +50 -0 (d:pkg/daemon/git)
    snapshot.go +50 -0 added (f:pkg/daemon/git/snapshot.go)
  protocol/ +2 -1 (d:pkg/protocol)
    timeline.go +2 -1 modified (f:pkg/protocol/timeline.go)
Zeta/ +1 -0 (d:Zeta)
  x.txt +1 -0 untracked (f:Zeta/x.txt)
a.go +0 -3 deleted (f:a.go)
README.md +1 -1 modified (f:README.md)
`
	if got != want {
		t.Fatalf("tree:\n%s\nwant:\n%s", got, want)
	}
	order := DiffTreeFiles(BuildDiffTree(files))
	wantOrder := []string{"internal/ui/workspace/diff_files.go", "internal/ui/workspace/diff_pane.go", "pkg/daemon/git/snapshot.go", "pkg/protocol/timeline.go", "Zeta/x.txt", "a.go", "README.md"}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("file order = %v, want %v", order, wantOrder)
	}
}

func TestBuildDiffTreeKeepsFileAndFolderOfOnePathApart(t *testing.T) {
	// A staged and an unstaged entry of one file show once; a file replaced by a folder of the same name shows both.
	files := []protocol.CheckoutDiffFile{
		{Path: "lib", Status: "deleted", Deletions: 1, Staged: true},
		{Path: "lib/a.go", Status: "added", Additions: 1},
		{Path: "lib/a.go", Status: "modified", Additions: 2},
	}
	got := renderTree(BuildDiffTree(files))
	want := `lib/ +1 -0 (d:lib)
  a.go +1 -0 added (f:lib/a.go)
lib +0 -1 deleted (f:lib)
`
	if got != want {
		t.Fatalf("tree:\n%s\nwant:\n%s", got, want)
	}
}

func TestBuildDiffTreeEmpty(t *testing.T) {
	if got := BuildDiffTree(nil); len(got) != 0 {
		t.Fatalf("tree of no files = %v", got)
	}
}

func TestIsTestPath(t *testing.T) {
	for path, want := range map[string]bool{
		"pkg/git/diff_test.go":          true,
		"web/src/app.test.tsx":          true,
		"web/src/app.spec.ts":           true,
		"test/fixtures/data.json":       true,
		"pkg/tests/helpers.go":          true,
		"web/src/__tests__/x.ts":        true,
		"pkg/git/diff.go":               false,
		"cmd/testing/main.go":           false,
		"docs/latest.md":                false,
		"pkg/contest/main.go":           false,
		"Tests/Snapshot.swift":          true,
		"internal/state/test_helper.go": false,
	} {
		if got := IsTestPath(path); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", path, got, want)
		}
	}
}
