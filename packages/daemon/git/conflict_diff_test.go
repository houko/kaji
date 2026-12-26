//go:build !js

package git

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWorkingTreeDiffDuringAConflict lists every changed file while a merge waits for its conflict to be resolved, each once.
func TestWorkingTreeDiffDuringAConflict(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	r.write("z.txt", "z\n")
	r.commitAll("more files")
	r.git("checkout", "-b", "other")
	r.write("app.txt", "one\nother\nthree\n")
	r.commitAll("other")
	r.git("checkout", "main")
	r.write("app.txt", "one\nmain\nthree\n")
	r.commitAll("main")
	if _, err := runGit(r.ctx, r.dir, "merge", "other"); err == nil {
		t.Fatal("no conflict")
	}
	r.write("a.txt", "changed\n")
	r.write("z.txt", "changed\n")
	for _, mode := range []protocol.CheckoutDiffMode{protocol.DiffModeWorkingTree, protocol.DiffModeAll} {
		files, err := NewService().Diff(r.ctx, r.dir, mode, "")
		if err != nil {
			t.Fatal(err)
		}
		var unstaged []string
		for _, f := range files {
			t.Logf("%s: %s staged=%v %s +%d -%d %q", mode, f.Path, f.Staged, f.Status, f.Additions, f.Deletions, f.Patch)
			if !f.Staged {
				unstaged = append(unstaged, f.Path)
			}
			if f.Path == "app.txt" && !f.Staged && !strings.Contains(f.Patch, "+other") {
				t.Errorf("%s: the conflicted file has the patch %q", mode, f.Patch)
			}
		}
		if slices.Sort(unstaged); !slices.Equal(unstaged, []string{"a.txt", "app.txt", "z.txt"}) {
			t.Errorf("%s: changed files = %v", mode, unstaged)
		}
	}
}

// TestWorkingTreeDiffSaysThatItFailed must not pass an unreadable index off as a checkout without changes.
func TestWorkingTreeDiffSaysThatItFailed(t *testing.T) {
	r := newTestRepo(t)
	r.write("app.txt", "changed\n")
	if err := os.WriteFile(filepath.Join(r.dir, ".git", "index"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if files, err := NewService().Diff(r.ctx, r.dir, protocol.DiffModeWorkingTree, ""); err == nil {
		t.Fatalf("files = %+v without an error", files)
	}
}
