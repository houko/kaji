package design

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/logo"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFindDrawnLogo(t *testing.T) {
	all := []drawnLogo{
		{Concept: logo.Concept{Name: "First"}},
		{Concept: logo.Concept{Name: "Second"}},
	}
	if got := findDrawnLogo(all, "Second"); got.Name != "Second" {
		t.Fatalf("got %q, want Second", got.Name)
	}
	if got := findDrawnLogo(all, "Missing"); got.Name != "First" {
		t.Fatalf("got %q, want First fallback", got.Name)
	}
}

func TestExtractDesignPathsOrder(t *testing.T) {
	base := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	files := []protocol.FileEntry{
		{Path: "README.md", ModTime: base},
		{Path: "designs/web-old.html", ModTime: base.Add(-2 * time.Hour)},
		{Path: "designs", IsDir: true, ModTime: base},
		{Path: "designs/web-new.html", ModTime: base.Add(-1 * time.Hour)},
	}
	got := extractDesignPaths(files)
	want := []string{"designs/web-new.html", "designs/web-old.html"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func BenchmarkLogoLookup(b *testing.B) {
	all := []drawnLogo{
		{Concept: logo.Concept{Name: "Geometric Crest"}},
		{Concept: logo.Concept{Name: "Minimal Monogram"}},
		{Concept: logo.Concept{Name: "Ribbon Mark"}},
		{Concept: logo.Concept{Name: "Abstract Forge"}},
		{Concept: logo.Concept{Name: "Orbital Ring"}},
		{Concept: logo.Concept{Name: "Origami Flame"}},
	}
	chosen := "Orbital Ring"
	b.ReportAllocs()
	b.ResetTimer()
	var sink drawnLogo
	for range b.N {
		sink = findDrawnLogo(all, chosen)
	}
	if sink.Name != chosen {
		b.Fatalf("got %q, want %q", sink.Name, chosen)
	}
}

func BenchmarkDesignFileFilterSort(b *testing.B) {
	baseTime := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	files := make([]protocol.FileEntry, 0, 400)
	for i := range 380 {
		files = append(files, protocol.FileEntry{
			Path:    "src/pkg/file_" + strconv.Itoa(i) + ".go",
			ModTime: baseTime.Add(-time.Duration(i) * time.Minute),
		})
	}
	for i := range 20 {
		files = append(files, protocol.FileEntry{
			Path:    "designs/web-" + strconv.Itoa(i) + ".html",
			ModTime: baseTime.Add(-time.Duration(i*7) * time.Minute),
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for range b.N {
		sink = extractDesignPaths(files)
	}
	if len(sink) != 20 {
		b.Fatalf("len = %d, want 20", len(sink))
	}
}
