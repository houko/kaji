//go:build !js

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergeBranchLeavesNoConflictBehind(t *testing.T) {
	r := newTestRepo(t)
	base := strings.TrimSpace(mustGit(t, r.dir, "branch", "--show-current"))
	file := filepath.Join(r.dir, "clash.txt")
	commit := func(body string) {
		t.Helper()
		writeFile(t, file, body)
		mustGit(t, r.dir, "add", "clash.txt")
		mustGit(t, r.dir, "commit", "-m", "clash")
	}
	commit("one\n")
	mustGit(t, r.dir, "checkout", "-b", "lane")
	commit("lane\n")
	mustGit(t, r.dir, "checkout", base)
	commit("base\n")

	if _, err := r.svc.MergeBranch(r.ctx, r.dir, "lane"); err == nil || !strings.Contains(err.Error(), "clash.txt") {
		t.Fatalf("conflicting merge = %v, want the file named", err)
	}
	if st := strings.TrimSpace(mustGit(t, r.dir, "status", "--porcelain")); st != "" {
		t.Fatalf("the failed merge left %q", st)
	}

	// A merge the user is resolving is not aborted.
	if _, err := runGit(r.ctx, r.dir, "merge", "--no-edit", "lane"); err == nil {
		t.Fatal("expected a conflict")
	}
	writeFile(t, file, "half resolved\n")
	if _, err := r.svc.MergeBranch(r.ctx, r.dir, "lane"); err == nil {
		t.Fatal("merged on top of an unfinished merge")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "half resolved\n" {
		t.Fatalf("the user's merge was dropped: %q, %v", b, err)
	}
}
