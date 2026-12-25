//go:build !js

package git

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOwnHomeIsNotRead has the daemon's Kaji home inside the repository, as in a dotfiles repository. Its files are listed, and none is opened.
func TestOwnHomeIsNotRead(t *testing.T) {
	const secret = "row of the database\n"
	for _, home := range []string{".kaji", "."} {
		r := newTestRepo(t)
		r.svc.Home = filepath.Join(r.dir, home)
		// The user's own ignore file can cover databases.
		r.git("config", "core.excludesFile", filepath.Join(r.root, "none"))
		db := filepath.ToSlash(filepath.Join(home, "run", "kaji.db"))
		r.write(db, secret)
		r.git("remote", "add", "origin", filepath.Join(r.root, "origin.git"))
		if home != "." {
			r.write("mine.txt", "my line\n")
		}

		resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeAll})
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(resp.Files, func(f protocol.CheckoutDiffFile) bool { return f.Path == db })
		if i < 0 || resp.Files[i].NewContent != "" || resp.Files[i].NewBlob != "" || resp.Files[i].Additions != 0 {
			t.Fatalf("diff with the home at %q = %+v", home, resp.Files)
		}
		if home != "." && !slices.ContainsFunc(resp.Files, func(f protocol.CheckoutDiffFile) bool { return f.Path == "mine.txt" && f.NewContent == "my line\n" }) {
			t.Fatalf("the user's own file is not shown: %+v", resp.Files)
		}
		want := 1
		if home == "." {
			want = 0
		}
		if st := r.svc.LocalStatus(r.ctx, r.dir, ""); st.Additions != want || st.Untracked != want+1 {
			t.Fatalf("status with the home at %q = %+v, want +%d", home, st, want)
		}
		if _, err := r.svc.FileVersion(r.ctx, r.dir, db, blobID([]byte(secret)), 1<<20); err == nil {
			t.Fatal("the version of an own file was read")
		}
		if d, err := r.svc.PendingCommitDiff(r.ctx, r.dir); err != nil || strings.Contains(d.Patch, "row of") || !slices.ContainsFunc(d.Files, func(f DiffStat) bool { return f.Path == db }) {
			t.Fatalf("pending diff = %+v, %v", d, err)
		}
		snap, err := r.svc.BuildMoveSnapshot(r.ctx, r.dir, defaultMoveOptions(t))
		if err != nil || !slices.ContainsFunc(snap.Skipped, func(s protocol.AgentMoveSkipped) bool { return s.Path == db }) {
			t.Fatalf("move skipped %+v, %v", snap.Skipped, err)
		}

		r.write(".gitignore", "kaji.db\n")
		r.write(".worktreeinclude", "kaji.db\n")
		if copied, err := r.svc.ApplyWorktreeInclude(r.ctx, r.dir, t.TempDir()); err != nil || len(copied) != 0 {
			t.Fatalf("copied %q into a worktree, %v", copied, err)
		}
		// The copy in the main checkout has the same content, which only reading both would tell.
		main := t.TempDir()
		r.writeIn(main, db, secret)
		if got := r.svc.AtRiskLocalFiles(r.ctx, r.dir, main); !got.Unknown {
			t.Fatalf("local files at risk = %+v, want unknown", got)
		}
	}
}

// A bot's checkout lies in the Kaji home, and its files are the user's.
func TestCheckoutInsideTheHomeIsRead(t *testing.T) {
	r := newTestRepo(t)
	r.svc.Home = r.root
	r.write("mine.txt", "my line\n")
	resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{})
	if err != nil || len(resp.Files) != 1 || resp.Files[0].NewContent != "my line\n" {
		t.Fatalf("diff = %+v, %v", resp.Files, err)
	}
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); st.Additions != 1 {
		t.Fatalf("status = %+v, want +1", st)
	}
}
