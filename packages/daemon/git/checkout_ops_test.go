//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type testRepo struct {
	t    *testing.T
	dir  string
	ctx  context.Context
	svc  *Service
	root string
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &testRepo{t: t, dir: dir, ctx: context.Background(), svc: NewService(), root: root}
	r.git("init", "-b", "main")
	r.git("config", "user.email", "test@kaji.dev")
	r.git("config", "user.name", "Kaji Test")
	r.git("config", "commit.gpgsign", "false")
	r.write("app.txt", "one\ntwo\nthree\n")
	r.commitAll("initial commit")
	return r
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	return r.gitIn(r.dir, args...)
}

func (r *testRepo) gitIn(dir string, args ...string) string {
	r.t.Helper()
	out, err := runGit(r.ctx, dir, args...)
	if err != nil {
		r.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func (r *testRepo) write(rel, content string) {
	r.t.Helper()
	r.writeIn(r.dir, rel, content)
}

func (r *testRepo) writeIn(dir, rel, content string) {
	r.t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) commitAll(msg string) {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-m", msg)
}

func checkoutCode(err error) protocol.CheckoutErrorCode {
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

func TestMergeToBaseMergeAndSquashRestoreBranch(t *testing.T) {
	r := newTestRepo(t)
	r.git("checkout", "-b", "feat/a")
	r.write("feature.txt", "feature\n")
	r.commitAll("feat: add feature")

	opCwd, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "origin/main"})
	if err != nil {
		t.Fatalf("merge to base: %v", err)
	}
	if filepath.Clean(opCwd) != filepath.Clean(r.gitIn(r.dir, "rev-parse", "--show-toplevel")) {
		t.Fatalf("operation cwd = %q", opCwd)
	}
	if got := r.git("rev-parse", "--abbrev-ref", "HEAD"); got != "feat/a" {
		t.Fatalf("original branch not restored: %q", got)
	}
	if got := r.git("show", "main:feature.txt"); got != "feature" {
		t.Fatalf("main missing merged file: %q", got)
	}

	r.write("second.txt", "second\n")
	r.commitAll("feat: second")
	if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", Strategy: protocol.MergeMethodSquash}); err != nil {
		t.Fatalf("squash merge: %v", err)
	}
	if subj := r.git("log", "-1", "--format=%s", "main"); subj != "Squash merge feat/a into main" {
		t.Fatalf("squash commit subject = %q", subj)
	}
	if parents := strings.Fields(r.git("log", "-1", "--format=%P", "main")); len(parents) != 1 {
		t.Fatalf("squash merge should have one parent, got %v", parents)
	}
}

func TestMergeToBaseRejectsSelfAndDirty(t *testing.T) {
	r := newTestRepo(t)
	if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"}); checkoutCode(err) != protocol.CheckoutErrNotAllowed {
		t.Fatalf("merging main into itself: %v", err)
	}
	r.git("checkout", "-b", "feat/b")
	r.write("app.txt", "dirty\n")
	if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", RequireCleanTarget: true}); checkoutCode(err) != protocol.CheckoutErrNotAllowed {
		t.Fatalf("dirty merge: %v", err)
	}
	if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: t.TempDir(), BaseRef: "main"}); checkoutCode(err) != protocol.CheckoutErrNotGitRepo {
		t.Fatalf("non repo: %v", err)
	}
}

func TestMergeToBaseConflictAbortsAndRestores(t *testing.T) {
	r := newTestRepo(t)
	r.git("checkout", "-b", "feat/c")
	r.write("app.txt", "feature side\n")
	r.commitAll("feat: change app")
	r.git("checkout", "main")
	r.write("app.txt", "main side\n")
	r.commitAll("chore: change app on main")
	r.git("checkout", "feat/c")

	_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"})
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrMergeConflict {
		t.Fatalf("expected merge conflict, got %v", err)
	}
	if len(ce.ConflictFiles) != 1 || ce.ConflictFiles[0] != "app.txt" {
		t.Fatalf("conflict files = %v", ce.ConflictFiles)
	}
	if got := r.git("rev-parse", "--abbrev-ref", "HEAD"); got != "feat/c" {
		t.Fatalf("branch after conflict = %q", got)
	}
	if st := r.git("status", "--porcelain"); st != "" {
		t.Fatalf("merge left changes behind: %q", st)
	}

	// The squash path has no MERGE_HEAD; it must still be cleaned up.
	_, err = r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", Strategy: protocol.MergeMethodSquash})
	if checkoutCode(err) != protocol.CheckoutErrMergeConflict {
		t.Fatalf("expected squash conflict, got %v", err)
	}
	if st := r.git("status", "--porcelain"); st != "" {
		t.Fatalf("squash merge left changes behind: %q", st)
	}
}

func TestMergeToBaseUsesBaseWorktree(t *testing.T) {
	r := newTestRepo(t)
	wt := filepath.Join(r.root, "wt-feature")
	if _, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/wt", "main", wt); err != nil {
		t.Fatal(err)
	}
	r.writeIn(wt, "wt.txt", "from worktree\n")
	r.gitIn(wt, "add", "-A")
	r.gitIn(wt, "commit", "-m", "feat: worktree change")

	opCwd, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: wt, BaseRef: "main"})
	if err != nil {
		t.Fatalf("merge from worktree: %v", err)
	}
	mainRoot := r.git("rev-parse", "--show-toplevel")
	if filepath.Clean(opCwd) != filepath.Clean(mainRoot) {
		t.Fatalf("expected merge in base worktree %q, got %q", mainRoot, opCwd)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "wt.txt")); err != nil {
		t.Fatalf("base worktree missing merged file: %v", err)
	}
	if got := r.gitIn(wt, "rev-parse", "--abbrev-ref", "HEAD"); got != "feat/wt" {
		t.Fatalf("feature worktree switched branch: %q", got)
	}
}

func TestMergeFromBase(t *testing.T) {
	r := newTestRepo(t)
	r.git("checkout", "-b", "feat/d")
	r.git("checkout", "main")
	r.write("base.txt", "base\n")
	r.commitAll("chore: base moves")
	r.git("checkout", "feat/d")

	if err := r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "main"}); err != nil {
		t.Fatalf("merge from base: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "base.txt")); err != nil {
		t.Fatalf("base change not merged: %v", err)
	}

	r.write("app.txt", "dirty\n")
	if err := r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir}); checkoutCode(err) != protocol.CheckoutErrNotAllowed {
		t.Fatalf("dirty merge from base: %v", err)
	}
	r.git("checkout", "--", "app.txt")

	r.write("app.txt", "feature edit\n")
	r.commitAll("feat: edit app")
	r.git("checkout", "main")
	r.write("app.txt", "main edit\n")
	r.commitAll("chore: edit app on main")
	r.git("checkout", "feat/d")
	err := r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "main"})
	if checkoutCode(err) != protocol.CheckoutErrMergeConflict {
		t.Fatalf("expected conflict, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(r.dir, ".git", "MERGE_HEAD")); !os.IsNotExist(statErr) {
		t.Fatal("merge was not aborted")
	}
}

func TestMostAheadBaseRefPrefersOrigin(t *testing.T) {
	r := newTestRepo(t)
	head := r.git("rev-parse", "HEAD")
	r.write("ahead.txt", "x\n")
	r.commitAll("ahead on origin")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("reset", "--hard", head)
	got, err := r.svc.mostAheadBaseRef(r.ctx, r.dir, "main")
	if err != nil || got != "refs/remotes/origin/main" {
		t.Fatalf("mostAheadBaseRef = %q, %v", got, err)
	}
	if _, err := r.svc.mostAheadBaseRef(r.ctx, r.dir, "missing"); err == nil {
		t.Fatal("expected error for missing base")
	}
}

func TestRenameAndValidateBranch(t *testing.T) {
	r := newTestRepo(t)
	r.git("checkout", "-b", "feat/old")
	if _, err := r.svc.RenameBranch(r.ctx, r.dir, "Bad Name"); checkoutCode(err) != protocol.CheckoutErrNotAllowed {
		t.Fatalf("invalid slug accepted: %v", err)
	}
	got, err := r.svc.RenameBranch(r.ctx, r.dir, "feat/new-name")
	if err != nil || got != "feat/new-name" {
		t.Fatalf("rename = %q, %v", got, err)
	}

	if v := r.svc.ValidateBranch(r.ctx, r.dir, "main"); !v.Exists || v.IsRemote || v.ResolvedRef != "main" {
		t.Fatalf("validate main = %+v", v)
	}
	r.git("update-ref", "refs/remotes/origin/release", "HEAD")
	if v := r.svc.ValidateBranch(r.ctx, r.dir, "release"); !v.Exists || !v.IsRemote || v.ResolvedRef != "origin/release" {
		t.Fatalf("validate remote = %+v", v)
	}
	if v := r.svc.ValidateBranch(r.ctx, r.dir, "nope"); v.Exists || v.Error != "" {
		t.Fatalf("validate missing = %+v", v)
	}
	if v := r.svc.ValidateBranch(r.ctx, r.dir, "bad..name"); v.Error == "" {
		t.Fatalf("validate malformed = %+v", v)
	}
	r.git("checkout", "--detach")
	if _, err := r.svc.RenameBranch(r.ctx, r.dir, "feat/x"); checkoutCode(err) != protocol.CheckoutErrNotAllowed {
		t.Fatalf("detached rename: %v", err)
	}
}

func TestValidateBranchSlug(t *testing.T) {
	for slug, ok := range map[string]bool{"feat/ok-1": true, "": false, "-x": false, "a--b": false, "UPPER": false, strings.Repeat("a", 101): false} {
		if err := ValidateBranchSlug(slug); (err == nil) != ok {
			t.Errorf("ValidateBranchSlug(%q) = %v", slug, err)
		}
	}
}

func TestCommitDiff(t *testing.T) {
	r := newTestRepo(t)
	root := r.git("rev-parse", "HEAD")
	r.write("app.txt", "one\nTWO\nthree\n")
	r.write("new.txt", "brand new\n")
	r.commitAll("feat: edit")
	head := r.git("rev-parse", "HEAD")

	resp, err := r.svc.CommitDiff(r.ctx, r.dir, head[:8], "", "")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Sha != head || resp.Subject != "feat: edit" || len(resp.Files) != 2 {
		t.Fatalf("commit diff = %+v", resp)
	}
	for _, f := range resp.Files {
		switch f.Path {
		case "app.txt":
			if f.Status != "modified" || f.Additions != 1 || f.Deletions != 1 || f.OldContent != "one\ntwo\nthree\n" || f.NewContent != "one\nTWO\nthree\n" {
				t.Fatalf("app.txt = %+v", f)
			}
		case "new.txt":
			if f.Status != "added" || f.Additions != 1 {
				t.Fatalf("new.txt = %+v", f)
			}
		}
	}
	if !strings.Contains(resp.Patch, "+TWO") || !strings.Contains(resp.Patch, "+brand new") {
		t.Fatalf("patch = %q", resp.Patch)
	}

	one, err := r.svc.CommitDiff(r.ctx, r.dir, head, "new.txt", "")
	if err != nil || len(one.Files) != 1 || one.Files[0].Path != "new.txt" {
		t.Fatalf("file diff = %+v, %v", one, err)
	}
	first, err := r.svc.CommitDiff(r.ctx, r.dir, root, "", "")
	if err != nil || len(first.Files) != 1 || first.Files[0].Status != "added" {
		t.Fatalf("root commit diff = %+v, %v", first, err)
	}
	if _, err := r.svc.CommitDiff(r.ctx, r.dir, "deadbeef", "", ""); err == nil {
		t.Fatal("expected unknown commit error")
	}

	r.git("mv", "new.txt", "renamed.txt")
	r.commitAll("refactor: rename")
	head = r.git("rev-parse", "HEAD")
	moved, err := r.svc.CommitDiff(r.ctx, r.dir, head, "renamed.txt", "new.txt")
	if err != nil || len(moved.Files) != 1 || moved.Files[0].Status != "renamed" || moved.Files[0].OldPath != "new.txt" {
		t.Fatalf("renamed file diff = %+v, %v", moved, err)
	}
}

func TestDiffWithOptionsModes(t *testing.T) {
	r := newTestRepo(t)
	r.git("checkout", "-b", "feat/e")
	r.write("committed.txt", "c\n")
	r.commitAll("feat: committed")
	r.write("app.txt", "one\n  two\nthree\n") // whitespace-only change
	r.write("bin.dat", "\x00\x01\x02binary")  // untracked binary
	r.write("untracked.txt", "u1\nu2\n")      // untracked text
	r.writeIn(r.dir, "staged.txt", "s\n")     // staged new file
	r.git("add", "staged.txt")

	paths := func(files []protocol.CheckoutDiffFile) map[string]protocol.CheckoutDiffFile {
		m := map[string]protocol.CheckoutDiffFile{}
		for _, f := range files {
			m[f.Path] = f
		}
		return m
	}

	wt, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeWorkingTree})
	if err != nil {
		t.Fatal(err)
	}
	got := paths(wt.Files)
	if _, ok := got["app.txt"]; !ok {
		t.Fatalf("whitespace change missing without ignore: %v", got)
	}
	if !got["bin.dat"].Binary || got["untracked.txt"].Additions != 2 || !got["staged.txt"].Staged {
		t.Fatalf("working tree files = %+v", wt.Files)
	}

	ws, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeWorkingTree, IgnoreWhitespace: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := paths(ws.Files)["app.txt"]; ok {
		t.Fatal("whitespace-only change should be dropped with ignoreWhitespace")
	}

	all, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	ag := paths(all.Files)
	for _, p := range []string{"committed.txt", "app.txt", "staged.txt", "untracked.txt", "bin.dat"} {
		if _, ok := ag[p]; !ok {
			t.Fatalf("all mode missing %s: %+v", p, all.Files)
		}
	}
	if ag["untracked.txt"].Status != "added" || ag["committed.txt"].NewContent != "c\n" {
		t.Fatalf("all mode entries = %+v", all.Files)
	}

	base, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(base.Files) != 1 || base.Files[0].Path != "committed.txt" {
		t.Fatalf("branch base = %+v", base.Files)
	}

	// A path removed from the index but still on disk counts as modified in "all" mode.
	r.git("rm", "--cached", "-q", "committed.txt")
	r.write("committed.txt", "c2\n")
	all2, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if f := paths(all2.Files)["committed.txt"]; f.Status != "added" || f.NewContent != "c2\n" {
		t.Fatalf("index-removed file in all mode = %+v", f)
	}
}

// TestDiffMissingBaseComparesHEAD covers a base branch that no longer exists, as after renaming the checked-out base: the branch comparisons fall back to HEAD instead of failing, so "all" still lists the uncommitted changes.
func TestDiffMissingBaseComparesHEAD(t *testing.T) {
	r := newTestRepo(t)
	r.git("branch", "-m", "main", "feat/renamed")
	r.write("app.txt", "one\ntwo\nfour\n")

	all, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Files) != 1 || all.Files[0].Path != "app.txt" || all.Files[0].NewContent != "one\ntwo\nfour\n" {
		t.Fatalf("all mode without its base = %+v", all.Files)
	}
	base, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(base.Files) != 0 {
		t.Fatalf("branch base without its base = %+v", base.Files)
	}
}

// TestDiffBaseOnlyOnOriginComparesOrigin covers a base branch that exists only as origin's, as in a clone of a feature branch: the branch comparisons use origin's base and still list the branch's commits.
func TestDiffBaseOnlyOnOriginComparesOrigin(t *testing.T) {
	r := newTestRepo(t)
	r.git("update-ref", "refs/remotes/origin/main", "main")
	r.git("checkout", "-q", "-b", "feat/x")
	r.git("branch", "-D", "main")
	r.write("committed.txt", "c\n")
	r.commitAll("feature commit")

	base, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(base.Files) != 1 || base.Files[0].Path != "committed.txt" {
		t.Fatalf("branch base against origin/main = %+v", base.Files)
	}
}

func TestDiffTotalCapTruncates(t *testing.T) {
	r := newTestRepo(t)
	big := strings.Repeat("0123456789abcdef\n", 40*1024) // ~680KB each
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		r.write(name, big)
	}
	resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Truncated || len(resp.Files) != 4 {
		t.Fatalf("expected truncated response with all files listed, got truncated=%v files=%d", resp.Truncated, len(resp.Files))
	}
	if f := resp.Files[3]; !f.Deferred || f.NewContent != "" || f.Additions != 40*1024 {
		t.Fatalf("a file past the cap should be deferred with its stats: deferred=%v content=%d bytes +%d", f.Deferred, len(f.NewContent), f.Additions)
	}
}

// numbered is n lines of 21 bytes, the one at edit different.
func numbered(n, edit int, text string) string {
	var b strings.Builder
	for i := range n {
		if i == edit {
			b.WriteString(text + "\n")
			continue
		}
		fmt.Fprintf(&b, "line %06d ........\n", i)
	}
	return b.String()
}

// TestDiffLeavesNoFileUnexplained runs every comparison over a change past the total size cap that also holds a file past the cap for one: each file carries its contents, its patch or the reason it does not, and a deferred one loads in full by path.
func TestDiffLeavesNoFileUnexplained(t *testing.T) {
	r := newTestRepo(t)
	const bigLines, lines = 32000, 16000 // 672 KB and 336 KB
	names := []string{"b.txt", "c.txt", "d.txt", "e.txt", "f.txt"}
	r.write("a-big.txt", numbered(bigLines, -1, ""))
	for _, name := range names {
		r.write(name, numbered(lines, -1, ""))
	}
	r.commitAll("tables")
	base := r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "-b", "feat/edit")
	edit := func(text string) {
		t.Helper()
		r.write("a-big.txt", numbered(bigLines, bigLines-1, text))
		for _, name := range names {
			r.write(name, numbered(lines, lines/2, text))
		}
	}

	check := func(what string, files []protocol.CheckoutDiffFile, load func(path string) []protocol.CheckoutDiffFile) {
		t.Helper()
		deferred := 0
		for _, f := range files {
			switch {
			case f.Path == "a-big.txt":
				if !f.TooLarge || f.Deferred || f.OldContent != "" || f.NewContent != "" || !strings.Contains(f.Patch, "+edited") || f.OldBlob != r.git("rev-parse", base+":a-big.txt") || f.NewBlob != r.git("hash-object", "a-big.txt") {
					t.Errorf("%s: a-big.txt too large=%v deferred=%v contents %d/%d bytes, patch %d bytes, blobs %q %q", what, f.TooLarge, f.Deferred, len(f.OldContent), len(f.NewContent), len(f.Patch), f.OldBlob, f.NewBlob)
				}
			case f.Deferred:
				deferred++
				if f.Generated || f.Patch != "" || f.OldContent != "" || f.NewContent != "" || f.NewBlob != r.git("hash-object", f.Path) {
					t.Errorf("%s: deferred %s generated=%v, patch %d bytes, contents %d/%d bytes, new blob %q", what, f.Path, f.Generated, len(f.Patch), len(f.OldContent), len(f.NewContent), f.NewBlob)
				}
				loaded := load(f.Path)
				if len(loaded) != 1 || loaded[0].Deferred || loaded[0].TooLarge || !strings.Contains(loaded[0].NewContent, "edited") || loaded[0].NewBlob != "" {
					t.Errorf("%s: loading %s by its path did not bring its contents (%d files)", what, f.Path, len(loaded))
				}
			case f.NewContent == "" || f.NewBlob != "" || f.OldBlob != "":
				t.Errorf("%s: %s has neither contents nor a reason, or carries blob ids it does not need: %q %q", what, f.Path, f.OldBlob, f.NewBlob)
			}
		}
		if deferred == 0 {
			t.Errorf("%s: no file is deferred", what)
		}
	}
	diff := func(what string, want int, opts DiffOptions) {
		t.Helper()
		resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Files) != want || !resp.Truncated {
			t.Fatalf("%s: %d files, truncated=%v, want %d", what, len(resp.Files), resp.Truncated, want)
		}
		check(what, resp.Files, func(path string) []protocol.CheckoutDiffFile {
			opts.Paths, opts.LoadGenerated = []string{path}, true
			one, err := r.svc.DiffWithOptions(r.ctx, r.dir, opts)
			if err != nil {
				t.Fatal(err)
			}
			return one.Files
		})
	}

	edit("edited")
	r.write("new.txt", "edited\n") // untracked, after the budget is gone
	diff("working tree", 7, DiffOptions{Mode: protocol.DiffModeWorkingTree})
	diff("all", 7, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "main"})
	diff("running turn", 7, DiffOptions{Mode: protocol.DiffModeTurn, FromRef: base})
	r.git("add", "-A")
	diff("staged", 7, DiffOptions{Mode: protocol.DiffModeStaged})
	r.git("commit", "-q", "-m", "edit")
	head := r.git("rev-parse", "HEAD")
	diff("branch", 7, DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "main"})
	diff("turn", 7, DiffOptions{Mode: protocol.DiffModeTurn, FromRef: base, ToRef: head})
	commit, err := r.svc.CommitDiff(r.ctx, r.dir, head, "", "")
	if err != nil {
		t.Fatal(err)
	}
	check("commit", commit.Files, func(path string) []protocol.CheckoutDiffFile {
		one, err := r.svc.CommitDiff(r.ctx, r.dir, head, path, "")
		if err != nil {
			t.Fatal(err)
		}
		return one.Files
	})
	if !strings.Contains(commit.Patch, "+++ b/a-big.txt") || !strings.Contains(commit.Patch, "# f.txt: diff omitted, too many changes") {
		t.Error("the commit's patch neither shows a-big.txt nor says that f.txt is missing")
	}

	// Another edit with the same line counts gives a deferred file another id, and undoing it the first one back.
	last := func() protocol.CheckoutDiffFile {
		t.Helper()
		resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "main"})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range resp.Files {
			if f.Path == "f.txt" && f.Deferred {
				return f
			}
		}
		t.Fatal("f.txt is not deferred")
		return protocol.CheckoutDiffFile{}
	}
	first := last()
	edit("edited again")
	second := last()
	if first.Additions != second.Additions || first.Deletions != second.Deletions || first.NewBlob == second.NewBlob || first.OldBlob != second.OldBlob {
		t.Errorf("deferred f.txt before %+v and after another edit %+v", first, second)
	}
	edit("edited")
	if got := last(); got.NewBlob != first.NewBlob {
		t.Errorf("deferred f.txt has id %q after the edit was undone, want %q", got.NewBlob, first.NewBlob)
	}
}

// TestDiffLoadsBothSidesOfADeferredPath covers paths a diff lists or reads twice: one with staged and unstaged changes, which are together past the total cap, and a renamed one, which stays a rename when both of its paths are asked for.
func TestDiffLoadsBothSidesOfADeferredPath(t *testing.T) {
	r := newTestRepo(t)
	const lines = 24000 // 504 KB
	r.write("a.txt", numbered(lines, -1, ""))
	r.write("old.txt", numbered(lines, 5, "the renamed one"))
	r.commitAll("tables")
	// Rewriting the head of a.txt puts about 200 KB in each patch on top of 1 MB of contents.
	rewrite := func(with string) {
		r.write("a.txt", strings.Replace(numbered(lines, -1, ""), "........", with, 5000))
	}
	rewrite("staged..")
	r.git("mv", "old.txt", "new.txt")
	r.git("add", "-A")
	rewrite("unstaged")

	resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeWorkingTree})
	if err != nil {
		t.Fatal(err)
	}
	deferred := map[string]bool{}
	for _, f := range resp.Files {
		deferred[fmt.Sprint(f.Path, " ", f.Staged)] = f.Deferred
	}
	if len(resp.Files) != 3 || !deferred["new.txt true"] || !deferred["a.txt false"] {
		t.Fatalf("files = %v, want the rename and the unstaged a.txt deferred", deferred)
	}
	loaded, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeWorkingTree, Paths: []string{"a.txt"}, LoadGenerated: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Files) != 2 || loaded.Truncated || loaded.Files[0].NewContent == "" || !strings.Contains(loaded.Files[1].NewContent, "unstaged") {
		t.Fatalf("loading a.txt gave %d files, truncated=%v", len(loaded.Files), loaded.Truncated)
	}
	renamed, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeWorkingTree, Paths: []string{"new.txt", "old.txt"}, LoadGenerated: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(renamed.Files) != 1 || renamed.Files[0].Status != "renamed" || renamed.Files[0].OldPath != "old.txt" || renamed.Files[0].NewContent == "" || renamed.Files[0].OldContent != renamed.Files[0].NewContent {
		t.Fatalf("loading the renamed file gave %v", diffPaths(renamed.Files))
	}
}

// TestDiffTooLargeFileOutOfIndex has a large file removed from the index but still on disk, which the "all" diff merges from a deletion and an untracked file: the deletion's patch must not pass for the file's change.
func TestDiffTooLargeFileOutOfIndex(t *testing.T) {
	r := newTestRepo(t)
	r.write("big.txt", numbered(32000, -1, ""))
	r.commitAll("table")
	r.git("rm", "--cached", "-q", "big.txt")
	r.write("big.txt", numbered(32000, 9, "edited"))
	resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Files) != 1 {
		t.Fatalf("files = %v", diffPaths(resp.Files))
	}
	if f := resp.Files[0]; f.Status != "modified" || !f.TooLarge || f.Patch != "" || f.NewContent != "" || f.NewBlob != r.git("hash-object", "big.txt") {
		t.Fatalf("status=%s too large=%v, patch %d bytes, content %d bytes, new blob %q", f.Status, f.TooLarge, len(f.Patch), len(f.NewContent), f.NewBlob)
	}
}

func TestParseNumstatZRename(t *testing.T) {
	got := parseNumstatZ("3\t1\t\x00old.go\x00new.go\x00-\t-\timg.png\x002\t0\tplain.txt\x00")
	if e := got["new.go"]; e.add != 3 || e.del != 1 {
		t.Fatalf("rename entry = %+v", e)
	}
	if !got["img.png"].binary || got["plain.txt"].add != 2 {
		t.Fatalf("entries = %+v", got)
	}
	files := parseRawZ(":100644 100644 aa11 bb22 R087\x00old.go\x00new.go\x00:100644 100644 cc33 0000 M\x00a.txt\x00:100644 000000 dd44 0000 D\x00gone.txt\x00", false)
	if len(files) != 3 || files[0].OldPath != "old.go" || files[0].Status != "renamed" || files[2].Status != "deleted" {
		t.Fatalf("raw = %+v", files)
	}
	if files[0].OldBlob != "aa11" || files[0].NewBlob != "bb22" || files[1].OldBlob != "cc33" || files[1].NewBlob != "" || files[2].OldBlob != "dd44" {
		t.Fatalf("raw blobs = %+v", files)
	}
}

func TestForgeHelpers(t *testing.T) {
	run, job := ParseActionsCheckURL("https://github.com/o/r/actions/runs/123456/job/789")
	if run != 123456 || job != 789 {
		t.Fatalf("parse url = %d %d", run, job)
	}
	if run, _ := ParseActionsCheckURL("https://ci.example.com/build/1"); run != 0 {
		t.Fatal("non-actions url should not parse")
	}
	long := strings.Repeat("line\n", 500)
	tail, truncated := tailLog(long)
	if !truncated || strings.Count(tail, "\n") != checkLogTailLines-1 {
		t.Fatalf("tail lines = %d truncated=%v", strings.Count(tail, "\n"), truncated)
	}
	items, err := parsePRTimeline([]byte(`{"reviews":[{"author":{"login":"rev"},"state":"APPROVED","body":"lgtm","submittedAt":"2026-01-02T00:00:00Z"}],"comments":[{"author":{"login":"bob"},"body":"first","url":"u","createdAt":"2026-01-01T00:00:00Z"}]}`))
	if err != nil || len(items) != 2 || items[0].Kind != "comment" || items[1].State != "approved" {
		t.Fatalf("timeline = %+v, %v", items, err)
	}
	if m, err := normalizeMergeMethod("Rebase"); err != nil || m != "rebase" {
		t.Fatalf("normalize = %q %v", m, err)
	}
	if _, err := normalizeMergeMethod("fast-forward"); err == nil {
		t.Fatal("unsupported method accepted")
	}
}

// TestDiffNamesBothVersionsOfAnImage checks that every comparison names the two versions of a changed image, and that each can be read as long as it exists.
func TestDiffNamesBothVersionsOfAnImage(t *testing.T) {
	r := newTestRepo(t)
	const first, second, third = "\x89PNG\r\n\x00first", "\x89PNG\r\n\x00second", "\x89PNG\r\n\x00third"
	r.write("logo.png", first)
	r.write("old.png", first+"old")
	r.write("data.bin", "\x00first")
	r.commitAll("images")
	r.write("logo.png", second)
	r.git("add", "logo.png")
	r.write("logo.png", third)
	r.write("data.bin", "\x00second")
	r.write("new.png", second+"new")
	r.git("rm", "-q", "old.png")

	version := func(f protocol.CheckoutDiffFile, blob string) string {
		t.Helper()
		if blob == "" {
			return ""
		}
		b, err := r.svc.FileVersion(r.ctx, r.dir, f.Path, blob, 1<<20)
		if err != nil {
			t.Fatalf("read %s of %s: %v", blob, f.Path, err)
		}
		return string(b)
	}
	diff := func(opts DiffOptions) map[string][2]string {
		t.Helper()
		resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][2]string{}
		for _, f := range resp.Files {
			name := f.Path
			if f.Staged {
				name += " staged"
			}
			if !f.Binary {
				t.Errorf("%s is not binary", name)
			}
			got[name] = [2]string{version(f, f.OldBlob), version(f, f.NewBlob)}
		}
		return got
	}
	for mode, want := range map[protocol.CheckoutDiffMode]map[string][2]string{
		"":                   {"logo.png staged": {first, second}, "old.png staged": {first + "old", ""}, "logo.png": {second, third}, "data.bin": {}, "new.png": {"", second + "new"}},
		protocol.DiffModeAll: {"logo.png": {first, third}, "old.png": {first + "old", ""}, "data.bin": {}, "new.png": {"", second + "new"}},
	} {
		if got := diff(DiffOptions{Mode: mode}); !maps.Equal(got, want) {
			t.Errorf("mode %q: versions %q, want %q", mode, got, want)
		}
	}

	stale := blobID([]byte(third))
	r.write("logo.png", first)
	if _, err := r.svc.FileVersion(r.ctx, r.dir, "logo.png", stale, 1<<20); err == nil {
		t.Error("a version that is gone must not be answered with the file as it is now")
	}
	for name, blob := range map[string]string{"an option": "--batch", "a revision": "HEAD:logo.png"} {
		if _, err := r.svc.FileVersion(r.ctx, r.dir, "logo.png", blob, 1<<20); err == nil {
			t.Errorf("%s was taken for a blob id", name)
		}
	}
	if _, err := r.svc.FileVersion(r.ctx, r.dir, "logo.png", blobID([]byte(first)), 4); err == nil {
		t.Error("a version over the limit must be refused")
	}
}
