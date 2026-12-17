//go:build (darwin && !ios) || windows || (linux && !android)

package kiln

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMovieInputs(t *testing.T) {
	r := Result{Dir: t.TempDir(), Model: "relative.glb"}
	if _, err := ExportMovie(t.Context(), "", r, nil); !errors.Is(err, ErrStageMissing) {
		t.Fatal(err)
	}
	if _, err := ExportMovie(t.Context(), "kaji-stage", r, nil); !errors.Is(err, ErrInput) {
		t.Fatal(err)
	}
}

func TestMovieExport(t *testing.T) {
	bin := os.Getenv("KAJI_STAGE_TEST_BINARY")
	if bin == "" || Binary() == "" {
		t.Skip("requires Kiln and KAJI_STAGE_TEST_BINARY")
	}
	r, err := Build(t.Context(), Binary(), t.TempDir(), Job{Template: "arcade"}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err = ExportMovie(ctx, bin, r, func(int) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(r.Dir, "Stage-*"))
	if err != nil || len(paths) != 0 {
		t.Fatalf("partial export %v: %v", paths, err)
	}
	last := 0
	movie, err := ExportMovie(t.Context(), bin, r, func(p int) {
		if p < last {
			t.Fatal("progress reversed")
		}
		last = p
	})
	if err != nil {
		t.Fatal(err)
	}
	if last != 100 || len(movie.Cover) == 0 || movie.Path == "" {
		t.Fatalf("missing output at %d%%", last)
	}
}
