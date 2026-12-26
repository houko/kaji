package explorer

import (
	"fmt"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestExplorerRowOpenAndHasDir(t *testing.T) {
	entries := []protocol.FileEntry{
		{Name: "main.go", Path: "main.go", IsDir: false},
		{Name: "pkg", Path: "pkg", IsDir: true},
		{Name: "a/b/c", Path: "a/b/c", IsDir: true},
		{Name: "b/c", Path: "root/a/b/c", IsDir: true},
	}
	expandedCases := []map[string]bool{
		{},
		{"pkg": true},
		{"a/b/c": true},
		{"a": true, "a/b": true, "a/b/c": true},
		{"root/a/b": true, "root/a/b/c": true},
		{"root/a/b/c": true},
	}
	for _, exp := range expandedCases {
		for _, e := range entries {
			want := e.IsDir && !slices.ContainsFunc(rowDirs(e), func(dir string) bool { return !exp[dir] })
			if got := rowOpen(e, exp); got != want {
				t.Errorf("rowOpen(%+v, %v) = %v, want %v", e, exp, got, want)
			}
		}
	}
	targets := []string{"main.go", "pkg", "a", "a/b", "a/b/c", "root", "root/a", "root/a/b", "root/a/b/c", "other"}
	for _, e := range entries {
		for _, target := range targets {
			want := slices.Contains(rowDirs(e), target)
			if got := rowHasDir(e, target); got != want {
				t.Errorf("rowHasDir(%+v, %q) = %v, want %v", e, target, got, want)
			}
		}
	}
}

func TestBuildTreeRowsStructure(t *testing.T) {
	all, open, _ := buildBenchTree()
	rows := buildTreeRows(all, open, nil)
	const wantTotal = 20 + 20*50
	if len(rows) != wantTotal {
		t.Fatalf("len(rows) = %d, want %d", len(rows), wantTotal)
	}
	for i := range 20 {
		dirIdx := i * 51
		dirRow := rows[dirIdx]
		if dirRow.Depth != 0 || dirRow.Entry == nil || !dirRow.Entry.IsDir {
			t.Fatalf("row %d: got %+v, want depth-0 dir", dirIdx, dirRow)
		}
		for j := range 50 {
			child := rows[dirIdx+1+j]
			if child.Depth != 1 || child.Entry == nil || child.Entry.IsDir {
				t.Fatalf("row %d: got %+v, want depth-1 file", dirIdx+1+j, child)
			}
		}
	}
}

func buildBenchTree() (map[string][]protocol.FileEntry, map[string]bool, []protocol.FileEntry) {
	all := make(map[string][]protocol.FileEntry, 60)
	open := make(map[string]bool, 60)
	flat := make([]protocol.FileEntry, 0, 1200)

	root := make([]protocol.FileEntry, 0, 20)
	for i := range 20 {
		dirPath := fmt.Sprintf("pkg/mod%d/sub", i)
		dirEntry := protocol.FileEntry{
			Name:  fmt.Sprintf("pkg/mod%d/sub", i),
			Path:  dirPath,
			IsDir: true,
		}
		root = append(root, dirEntry)
		flat = append(flat, dirEntry)
		open["pkg"] = true
		open[fmt.Sprintf("pkg/mod%d", i)] = true
		open[dirPath] = true

		children := make([]protocol.FileEntry, 0, 50)
		for j := range 50 {
			f := protocol.FileEntry{
				Name: fmt.Sprintf("file_%02d.go", j),
				Path: fmt.Sprintf("%s/file_%02d.go", dirPath, j),
			}
			children = append(children, f)
			flat = append(flat, f)
		}
		all[dirPath] = children
	}
	all[""] = root
	return all, open, flat
}

func BenchmarkExplorerTreeWalk1000(b *testing.B) {
	all, open, _ := buildBenchTree()
	b.ReportAllocs()
	b.ResetTimer()
	var sink []treeRow
	for range b.N {
		sink = buildTreeRows(all, open, nil)
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkExplorerRowOpen1000(b *testing.B) {
	_, open, flat := buildBenchTree()
	b.ReportAllocs()
	b.ResetTimer()
	var count int
	for range b.N {
		count = 0
		for _, e := range flat {
			if rowOpen(e, open) {
				count++
			}
		}
	}
	if count == 0 {
		b.Fatal("unexpected zero")
	}
}

func BenchmarkExplorerRevealScan1000(b *testing.B) {
	_, _, flat := buildBenchTree()
	target := "pkg/mod19/sub/file_49.go"
	b.ReportAllocs()
	b.ResetTimer()
	var hits int
	for range b.N {
		hits = 0
		for _, e := range flat {
			if rowHasDir(e, target) {
				hits++
			}
		}
	}
	if hits != 1 {
		b.Fatalf("got %d hits, want 1", hits)
	}
}
