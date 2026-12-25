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
		if err != nil || !slices.ContainsFunc(snap.Skipped, func(s protocol.SessionMoveSkipped) bool { return s.Path == db }) {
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

// TestOwnHomeIsNotRemoved has the daemon's home below the checkout, untracked but for one file, under a name that is a pattern to git and by a link.
func TestOwnHomeIsNotRemoved(t *testing.T) {
	const secret = "row of the database\n"
	r := newTestRepo(t)
	r.git("config", "core.excludesFile", filepath.Join(r.root, "none"))
	r.git("config", "status.showUntrackedFiles", "normal")
	home := filepath.Join(r.dir, "tools", "[k] aji")
	r.svc.Home = home
	r.write("tools/[k] aji/config.json", "{}\n")
	r.commitAll("config")
	dirty := func() {
		r.write("tools/[k] aji/config.json", "changed\n")
		r.write("tools/[k] aji/run/kaji.db", secret)
		r.write("tools/k aji/mine.txt", "mine\n")
		r.write("tools/mine.txt", "mine\n")
		r.write("app.txt", "edited\n")
	}
	intact := func(what string) {
		t.Helper()
		db, _ := os.ReadFile(filepath.Join(home, "run", "kaji.db"))
		config, _ := os.ReadFile(filepath.Join(home, "config.json"))
		if string(db) != secret || string(config) != "changed\n" {
			t.Fatalf("after %s the database is %q and the settings are %q", what, db, config)
		}
	}
	const own = `M "tools/[k] aji/config.json"` + "\n" + `?? "tools/[k] aji/run/"`

	dirty()
	for _, dir := range []string{r.dir, home} {
		for _, name := range []string{filepath.Join(home, "run"), home} {
			if err := r.svc.Discard(r.ctx, dir, []string{name}); err == nil || !strings.Contains(err.Error(), "belongs to Kaji") {
				t.Fatalf("discarding %s = %v, want it refused", name, err)
			}
		}
	}
	if err := r.svc.Discard(r.ctx, home, nil); err == nil || !strings.Contains(err.Error(), "belongs to Kaji") {
		t.Fatalf("discarding everything in the home = %v, want it refused", err)
	}
	for _, paths := range [][]string{{"tools"}, nil} {
		dirty()
		if err := r.svc.Discard(r.ctx, r.dir, paths); err != nil {
			t.Fatal(err)
		}
		intact("discard")
		want := own
		if paths != nil {
			want = "M app.txt\n " + own
		}
		if got := r.git("status", "--porcelain"); got != want {
			t.Fatalf("status after discarding %q = %q, want %q", paths, got, want)
		}
	}

	dirty()
	if _, err := r.svc.Stash(r.ctx, r.dir, "push", "aside"); err != nil {
		t.Fatal(err)
	}
	intact("stash push")
	if got := r.git("status", "--porcelain"); got != own {
		t.Fatalf("status after the stash = %q, want %q", got, own)
	}
	if _, err := r.svc.Stash(r.ctx, r.dir, "pop", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(r.dir, "tools", "mine.txt")); string(got) != "mine\n" {
		t.Fatalf("the stash brought back %q", got)
	}

	// The checkout is the home itself.
	r.svc.Home = r.dir
	before := r.git("status", "--porcelain")
	if err := r.svc.Discard(r.ctx, r.dir, nil); err == nil || !strings.Contains(err.Error(), "belongs to Kaji") {
		t.Fatalf("discard = %v, want it refused", err)
	}
	if _, err := r.svc.Stash(r.ctx, r.dir, "push", ""); err == nil || !strings.Contains(err.Error(), "belongs to Kaji") {
		t.Fatalf("stash push = %v, want it refused", err)
	}
	if got := r.git("status", "--porcelain"); got != before {
		t.Fatalf("status = %q, want %q", got, before)
	}

	// The home goes by the name of a link in the checkout.
	r = newTestRepo(t)
	real := t.TempDir()
	r.svc.Home = filepath.Join(r.dir, ".kaji")
	if err := os.Symlink(real, r.svc.Home); err != nil {
		t.Skip(err)
	}
	r.write("mine.txt", "mine\n")
	if err := r.svc.Discard(r.ctx, r.dir, nil); err != nil {
		t.Fatal(err)
	}
	if got := r.git("status", "--porcelain"); got != "?? .kaji" {
		t.Fatalf("status = %q, want only the link", got)
	}
}
