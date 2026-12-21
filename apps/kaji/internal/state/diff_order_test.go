package state

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOrderedPathsPutsGeneratedLast(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "go.sum", Generated: true},
		{Path: "b/z.go"},
		{Path: "a.go"},
		{Path: "b/gen/model.pb.go", Generated: true},
		{Path: "b/a.go"},
	}
	// Tree order: folders first, generated entries after their siblings, generated files after all others.
	if got, want := OrderedPaths(files, nil), []string{"b/a.go", "b/z.go", "a.go", "b/gen/model.pb.go", "go.sum"}; !slices.Equal(got, want) {
		t.Fatalf("tree order = %q, want %q", got, want)
	}
	// A ranked order leads; paths it does not know keep tree order after it, and generated files stay last.
	if got, want := OrderedPaths(files, []string{"go.sum", "a.go", "gone.go"}), []string{"a.go", "b/a.go", "b/z.go", "go.sum", "b/gen/model.pb.go"}; !slices.Equal(got, want) {
		t.Fatalf("ranked order = %q, want %q", got, want)
	}
}

func TestBuildDiffTreeGreysGeneratedFolders(t *testing.T) {
	nodes := BuildDiffTree([]protocol.CheckoutDiffFile{
		{Path: "vendor/x/x.go", Generated: true},
		{Path: "src/a.go"},
		{Path: "src/a.pb.go", Generated: true},
		{Path: "go.sum", Generated: true},
		{Path: "main.go"},
	})
	var names []string
	for _, n := range nodes {
		names = append(names, n.Name)
		if n.Name == "vendor/x" && !n.Generated {
			t.Errorf("a folder of generated files is generated")
		}
		if n.Name == "src" && n.Generated {
			t.Errorf("a folder with a hand-written file is not generated")
		}
	}
	if want := []string{"src", "main.go", "vendor/x", "go.sum"}; !slices.Equal(names, want) {
		t.Fatalf("roots = %q, want %q", names, want)
	}
}

func TestDiffRankFilesAndHash(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "a.go", Status: "modified", Staged: true, Additions: 2},
		{Path: "a.go", Status: "modified", Additions: 3, Deletions: 1},
		{Path: "go.sum", Status: "modified", Additions: 9, Generated: true},
	}
	got := DiffRankFiles(files)
	want := []protocol.CheckoutDiffRankFile{{Path: "a.go", Status: "modified", Additions: 5, Deletions: 1}, {Path: "go.sum", Status: "modified", Additions: 9, Generated: true}}
	if !slices.Equal(got, want) {
		t.Fatalf("DiffRankFiles = %+v, want %+v", got, want)
	}
	reversed := slices.Clone(files)
	slices.Reverse(reversed)
	if DiffOrderHash(files) != DiffOrderHash(reversed) {
		t.Fatal("the hash must not depend on the files' order")
	}
	changed := slices.Clone(files)
	changed[0].Additions++
	if DiffOrderHash(files) == DiffOrderHash(changed) {
		t.Fatal("the hash must change with the stats")
	}
}
