//go:build !js

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNewFilesCountWhenTheUserHidesThem works in a repository whose user has git status leave untracked files out, which must not make them deletable.
func TestNewFilesCountWhenTheUserHidesThem(t *testing.T) {
	r := newTestRepo(t)
	r.git("config", "status.showUntrackedFiles", "no")
	wt := filepath.Join(r.root, "wt")
	r.git("worktree", "add", "-b", "feat", wt)
	r.writeIn(wt, "new.txt", "hours of work\n")

	if !r.svc.Status(r.ctx, wt, "main").Dirty {
		t.Error("the status calls a worktree with a new file clean")
	}
	if dirty, err := r.svc.WorktreeDirty(r.ctx, wt, r.dir); err != nil || !dirty {
		t.Errorf("WorktreeDirty = %v, %v", dirty, err)
	}
	if dirty, err := r.svc.isDirty(r.ctx, wt); err != nil || !dirty {
		t.Errorf("isDirty = %v, %v", dirty, err)
	}
	if err := r.svc.refuseLosingWork(r.ctx, wt); err == nil {
		t.Error("finishing a removal would delete the new file")
	}
	if base, err := r.svc.SwarmBase(r.ctx, wt); err != nil || !base.Dirty {
		t.Errorf("SwarmBase = %+v, %v", base, err)
	}
	if err := r.svc.RemoveWorktree(r.ctx, r.dir, wt, false); err == nil {
		t.Error("a worktree with a new file was removed without force")
	}
	if _, err := os.Stat(filepath.Join(wt, "new.txt")); err != nil {
		t.Errorf("the new file is gone: %v", err)
	}
}

// TestDiffsDoNotFollowTheUsersDisplaySettings reads diffs where the user has git show them another way, such as through difftastic.
func TestDiffsDoNotFollowTheUsersDisplaySettings(t *testing.T) {
	for _, setting := range [][2]string{
		{"diff.external", "echo shown by another program #"},
		{"color.ui", "always"},
		{"color.diff", "always"},
		{"diff.noprefix", "true"},
		{"diff.mnemonicPrefix", "true"},
		{"diff.submodule", "log"},
		{"log.showSignature", "true"},
	} {
		t.Run(setting[0], func(t *testing.T) {
			r := newTestRepo(t)
			r.git("checkout", "-b", "feat")
			r.write("app.txt", "one\nTWO\nthree\n")
			r.commitAll("feat")
			r.write("app.txt", "one\nTWO\nTHREE\n")
			r.git("config", setting[0], setting[1])
			patchOf := func(what string, files []protocol.CheckoutDiffFile, err error, want string) {
				t.Helper()
				if err != nil || len(files) != 1 || files[0].Path != "app.txt" || files[0].Additions != 1 || files[0].Deletions != 1 || !strings.Contains(files[0].Patch, want) || strings.Contains(files[0].Patch, "\x1b") {
					t.Errorf("%s = %+v, %v", what, files, err)
				}
			}
			files, err := NewService().Diff(r.ctx, r.dir, protocol.DiffModeWorkingTree, "")
			patchOf("working tree", files, err, "\n-three\n+THREE")
			files, err = NewService().Diff(r.ctx, r.dir, protocol.DiffModeBranchBase, "main")
			patchOf("branch", files, err, "\n-two\n+TWO")

			commits, err := r.svc.Commits(r.ctx, protocol.CheckoutCommitsRequest{Cwd: r.dir})
			if err != nil || len(commits) != 2 || commits[0].Subject != "feat" {
				t.Errorf("commits = %+v, %v", commits, err)
			}
			if st := NewService().Status(r.ctx, r.dir, "main"); !st.Dirty || st.Additions != 1 || st.Deletions != 1 {
				t.Errorf("status = %+v", st)
			}
			for what, read := range map[string]func() (MetadataDiff, error){
				"pending commit": func() (MetadataDiff, error) { return r.svc.PendingCommitDiff(r.ctx, r.dir) },
				"branch summary": func() (MetadataDiff, error) { return r.svc.BranchDiff(r.ctx, r.dir, "main") },
			} {
				if d, err := read(); err != nil || len(d.Files) != 1 || !strings.Contains(d.Patch, "\n+T") {
					t.Errorf("%s = %+v, %v", what, d, err)
				}
			}
		})
	}
}
