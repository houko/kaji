//go:build !js

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeSized(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMeasureSpaceSumsTopLevelEntriesAndReclaimable(t *testing.T) {
	dir := t.TempDir()
	writeSized(t, filepath.Join(dir, "README.md"), 100)
	writeSized(t, filepath.Join(dir, "src", "main.go"), 300)
	writeSized(t, filepath.Join(dir, "node_modules", "react", "index.js"), 5000)
	writeSized(t, filepath.Join(dir, "packages", "web", "dist", "app.js"), 700)
	writeSized(t, filepath.Join(dir, "packages", "web", "index.ts"), 50)
	// A shared directory link into the main checkout is never followed.
	shared := t.TempDir()
	writeSized(t, filepath.Join(shared, "big.bin"), 9000)
	if err := os.Symlink(shared, filepath.Join(dir, ".venv")); err != nil {
		t.Fatal(err)
	}

	usage := MeasureSpace(context.Background(), dir, SpaceBudget{Deadline: 10 * time.Second, MaxEntries: 1000})
	if usage.Partial || usage.Error != "" {
		t.Fatalf("unexpected partial=%v error=%q", usage.Partial, usage.Error)
	}
	if usage.TotalBytes != 6150 {
		t.Fatalf("total = %d, want 6150", usage.TotalBytes)
	}
	if usage.ReclaimableBytes != 5700 {
		t.Fatalf("reclaimable = %d, want 5700 (node_modules plus nested dist)", usage.ReclaimableBytes)
	}
	if len(usage.Entries) == 0 || usage.Entries[0].Name != "node_modules" || !usage.Entries[0].Reclaimable || !usage.Entries[0].Dir {
		t.Fatalf("largest entry = %+v, want reclaimable node_modules first", usage.Entries)
	}
	for _, e := range usage.Entries {
		if e.Name == "packages" && (e.Bytes != 750 || e.Reclaimable) {
			t.Fatalf("packages entry = %+v, want 750 bytes and not reclaimable as a whole", e)
		}
		if e.Name == ".venv" && e.Bytes != 0 {
			t.Fatalf("followed the .venv link: %+v", e)
		}
	}
}

func TestMeasureSpaceStopsAtEntryBudget(t *testing.T) {
	dir := t.TempDir()
	for i := range 50 {
		writeSized(t, filepath.Join(dir, "logs", filepath.Base(t.Name())+string(rune('a'+i%26))+string(rune('a'+i/26))+".txt"), 10)
	}
	usage := MeasureSpace(context.Background(), dir, SpaceBudget{Deadline: 10 * time.Second, MaxEntries: 20})
	if !usage.Partial {
		t.Fatal("expected the entry budget to mark the measurement partial")
	}
	if usage.TotalBytes >= 500 {
		t.Fatalf("total = %d, expected the walk to stop early", usage.TotalBytes)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := range 600 {
		writeSized(t, filepath.Join(dir, "more", string(rune('a'+i%26))+string(rune('a'+(i/26)%26))+string(rune('a'+i/676))), 1)
	}
	if got := MeasureSpace(ctx, dir, SpaceBudget{MaxEntries: 1_000_000}); !got.Partial {
		t.Fatal("expected a cancelled context to mark the measurement partial")
	}
}
