//go:build !js

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm/kaji/pkg/protocol"
)

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runGit(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// moveRepos creates a bare origin with one pushed commit and two clones of it: the source an agent worked in and the destination's checkout.
func moveRepos(t *testing.T) (origin, src, dst string) {
	t.Helper()
	tmp := t.TempDir()
	origin = filepath.Join(tmp, "origin.git")
	mustGit(t, tmp, "init", "--bare", "-b", "main", origin)
	seed := filepath.Join(tmp, "seed")
	mustGit(t, tmp, "clone", "--quiet", origin, seed)
	mustGit(t, seed, "config", "user.email", "test@kaji.dev")
	mustGit(t, seed, "config", "user.name", "Kaji Test")
	writeFile(t, filepath.Join(seed, "app.go"), "package app\n")
	writeFile(t, filepath.Join(seed, ".gitignore"), ".env\n")
	mustGit(t, seed, "add", ".")
	mustGit(t, seed, "commit", "--quiet", "-m", "initial")
	mustGit(t, seed, "push", "--quiet", "origin", "main")
	src = filepath.Join(tmp, "src")
	dst = filepath.Join(tmp, "dst")
	for _, dir := range []string{src, dst} {
		mustGit(t, tmp, "clone", "--quiet", origin, dir)
		mustGit(t, dir, "config", "user.email", "test@kaji.dev")
		mustGit(t, dir, "config", "user.name", "Kaji Test")
	}
	return origin, src, dst
}

func defaultMoveOptions(t *testing.T) MoveSnapshotOptions {
	return MoveSnapshotOptions{Dir: t.TempDir(), MaxBytes: protocol.MaxAgentMoveBytes, MaxFiles: protocol.MaxAgentMoveFiles}
}

func partFile(dir string, parts []protocol.AgentMovePart, name string) string {
	for _, p := range parts {
		if p.Name == name {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

func TestMoveSnapshotRoundTrip(t *testing.T) {
	ctx := context.Background()
	svc := NewService()
	_, src, dst := moveRepos(t)

	// Unpushed work on a feature branch: a commit, a tracked edit, a binary file, untracked files and an ignored secret.
	mustGit(t, src, "switch", "--quiet", "-c", "feature/move")
	writeFile(t, filepath.Join(src, "lib.go"), "package app\n\nfunc Lib() {}\n")
	mustGit(t, src, "add", ".")
	mustGit(t, src, "commit", "--quiet", "-m", "add lib")
	writeFile(t, filepath.Join(src, "app.go"), "package app\n\nvar Edited = true\n")
	if err := os.WriteFile(filepath.Join(src, "logo.bin"), []byte{0, 1, 2, 255, 0, 7}, 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, src, "add", "logo.bin")
	writeFile(t, filepath.Join(src, "notes", "todo.md"), "- finish the move\n")
	if err := os.Symlink("notes/todo.md", filepath.Join(src, "TODO")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, ".env"), "SECRET=1\n")
	head := mustGit(t, src, "rev-parse", "HEAD")

	opts := defaultMoveOptions(t)
	snap, err := svc.BuildMoveSnapshot(ctx, filepath.Join(src, "notes"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Blockers) > 0 {
		t.Fatalf("blockers %+v", snap.Blockers)
	}
	if snap.Git.Branch != "feature/move" || snap.Git.HeadSHA != head || snap.Git.Subdir != "notes" || snap.Commits != 1 {
		t.Fatalf("snapshot git %+v commits %d", snap.Git, snap.Commits)
	}
	// app.go and logo.bin changed; notes/todo.md and TODO are untracked; .env is ignored.
	if snap.Files != 4 {
		t.Fatalf("files = %d, want 4", snap.Files)
	}
	for _, name := range []string{protocol.AgentMovePartBundle, protocol.AgentMovePartPatch, protocol.AgentMovePartUntracked} {
		if partFile(opts.Dir, snap.Parts, name) == "" {
			t.Fatalf("missing part %s in %+v", name, snap.Parts)
		}
	}
	if snap.Bytes != partsBytes(snap.Parts) || snap.Bytes <= 0 {
		t.Fatalf("bytes %d, parts %+v", snap.Bytes, snap.Parts)
	}

	branch, err := svc.PrepareMoveBranch(ctx, dst, snap.Git, partFile(opts.Dir, snap.Parts, protocol.AgentMovePartBundle), "kaji/fallback")
	if err != nil {
		t.Fatal(err)
	}
	if branch != "feature/move" {
		t.Fatalf("branch = %q", branch)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, dst, "worktree", "add", "--quiet", wt, branch)
	skipped, err := svc.ApplyMoveChanges(ctx, wt, partFile(opts.Dir, snap.Parts, protocol.AgentMovePartPatch), partFile(opts.Dir, snap.Parts, protocol.AgentMovePartUntracked))
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) > 0 {
		t.Fatalf("skipped %+v", skipped)
	}
	if got := mustGit(t, wt, "rev-parse", "HEAD"); got != head {
		t.Fatalf("worktree HEAD %s, want %s", got, head)
	}
	for name, want := range map[string]string{
		"app.go":        "package app\n\nvar Edited = true\n",
		"lib.go":        "package app\n\nfunc Lib() {}\n",
		"notes/todo.md": "- finish the move\n",
		"logo.bin":      string([]byte{0, 1, 2, 255, 0, 7}),
	} {
		b, err := os.ReadFile(filepath.Join(wt, name))
		if err != nil || string(b) != want {
			t.Fatalf("%s = %q, %v; want %q", name, b, err, want)
		}
	}
	if target, err := os.Readlink(filepath.Join(wt, "TODO")); err != nil || target != "notes/todo.md" {
		t.Fatalf("TODO symlink = %q, %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(wt, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ignored .env moved: %v", err)
	}
	// The destination shows the same uncommitted changes as the source.
	if got, want := mustGit(t, wt, "status", "--porcelain"), mustGit(t, src, "status", "--porcelain"); got != strings.ReplaceAll(want, "A  logo.bin", "?? logo.bin") && got != want {
		t.Fatalf("destination status\n%s\nsource status\n%s", got, want)
	}
}

func TestMoveSnapshotWithoutUnpushedCommits(t *testing.T) {
	ctx := context.Background()
	svc := NewService()
	_, src, dst := moveRepos(t)
	writeFile(t, filepath.Join(src, "app.go"), "package app\n\nvar X = 1\n")
	snap, err := svc.BuildMoveSnapshot(ctx, src, defaultMoveOptions(t))
	if err != nil || len(snap.Blockers) > 0 {
		t.Fatalf("snapshot %+v, %v", snap.Blockers, err)
	}
	if snap.Commits != 0 || len(snap.Parts) != 1 || snap.Parts[0].Name != protocol.AgentMovePartPatch {
		t.Fatalf("parts %+v commits %d", snap.Parts, snap.Commits)
	}
	// main is checked out in the destination's own checkout, so the move continues on the fallback branch.
	branch, err := svc.PrepareMoveBranch(ctx, dst, snap.Git, "", "kaji/continued")
	if err != nil {
		t.Fatal(err)
	}
	if branch != "kaji/continued" {
		t.Fatalf("branch = %q", branch)
	}
	if got := mustGit(t, dst, "rev-parse", branch); got != snap.Git.HeadSHA {
		t.Fatalf("fallback branch at %s, want %s", got, snap.Git.HeadSHA)
	}
}

func TestMoveSnapshotCaps(t *testing.T) {
	ctx := context.Background()
	svc := NewService()
	_, src, _ := moveRepos(t)
	writeFile(t, filepath.Join(src, "big.txt"), strings.Repeat("x", 4096))
	writeFile(t, filepath.Join(src, "other.txt"), "y")

	opts := defaultMoveOptions(t)
	opts.MaxBytes = 2048
	snap, err := svc.BuildMoveSnapshot(ctx, src, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Blockers) != 1 || snap.Blockers[0].Code != protocol.AgentMoveBlockTooLarge || snap.Bytes <= 4096 {
		t.Fatalf("blockers %+v bytes %d", snap.Blockers, snap.Bytes)
	}
	if entries, _ := os.ReadDir(opts.Dir); len(entries) != 0 || len(snap.Parts) != 0 {
		t.Fatalf("an oversized move wrote parts: %v %+v", entries, snap.Parts)
	}

	opts = defaultMoveOptions(t)
	opts.MaxFiles = 1
	snap, err = svc.BuildMoveSnapshot(ctx, src, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Blockers) != 1 || snap.Blockers[0].Code != protocol.AgentMoveBlockTooManyFiles || snap.Files != 2 {
		t.Fatalf("blockers %+v files %d", snap.Blockers, snap.Files)
	}
}

func TestMoveSnapshotRefusesUnportableRepositories(t *testing.T) {
	ctx := context.Background()
	svc := NewService()

	_, lfs, _ := moveRepos(t)
	writeFile(t, filepath.Join(lfs, "model.bin"), "version https://git-lfs.github.com/spec/v1\noid sha256:"+strings.Repeat("a", 64)+"\nsize 12\n")
	mustGit(t, lfs, "add", ".")
	mustGit(t, lfs, "commit", "--quiet", "-m", "lfs pointer")

	_, sub, _ := moveRepos(t)
	head := mustGit(t, sub, "rev-parse", "HEAD")
	mustGit(t, sub, "update-index", "--add", "--cacheinfo", "160000,"+head+",vendor/lib")

	noRemote := t.TempDir()
	mustGit(t, noRemote, "init", "--quiet", "-b", "main")
	mustGit(t, noRemote, "config", "user.email", "test@kaji.dev")
	mustGit(t, noRemote, "config", "user.name", "Kaji Test")
	writeFile(t, filepath.Join(noRemote, "a.txt"), "a")
	mustGit(t, noRemote, "add", ".")
	mustGit(t, noRemote, "commit", "--quiet", "-m", "a")

	for dir, want := range map[string]string{
		lfs:         protocol.AgentMoveBlockLFS,
		sub:         protocol.AgentMoveBlockSubmodules,
		noRemote:    protocol.AgentMoveBlockNoRemote,
		t.TempDir(): protocol.AgentMoveBlockNotRepo,
	} {
		snap, err := svc.BuildMoveSnapshot(ctx, dir, defaultMoveOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.Blockers) != 1 || snap.Blockers[0].Code != want {
			t.Fatalf("%s: blockers %+v, want %s", filepath.Base(dir), snap.Blockers, want)
		}
	}
}

func TestPrepareMoveBranchRefusesDivergedBranch(t *testing.T) {
	ctx := context.Background()
	svc := NewService()
	_, src, dst := moveRepos(t)
	mustGit(t, src, "switch", "--quiet", "-c", "feature/x")
	writeFile(t, filepath.Join(src, "a.txt"), "source")
	mustGit(t, src, "add", ".")
	mustGit(t, src, "commit", "--quiet", "-m", "source work")
	// The destination has its own commit on a branch of the same name, which no checkout has.
	mustGit(t, dst, "switch", "--quiet", "-c", "feature/x")
	writeFile(t, filepath.Join(dst, "b.txt"), "destination")
	mustGit(t, dst, "add", ".")
	mustGit(t, dst, "commit", "--quiet", "-m", "destination work")
	mustGit(t, dst, "switch", "--quiet", "main")
	before := mustGit(t, dst, "rev-parse", "feature/x")

	opts := defaultMoveOptions(t)
	snap, err := svc.BuildMoveSnapshot(ctx, src, opts)
	if err != nil || len(snap.Blockers) > 0 {
		t.Fatalf("snapshot %+v, %v", snap.Blockers, err)
	}
	tip, checkedOut, err := svc.MoveBranchState(ctx, dst, "feature/x")
	if err != nil || tip != before || checkedOut {
		t.Fatalf("branch state %s %v %v", tip, checkedOut, err)
	}
	_, err = svc.PrepareMoveBranch(ctx, dst, snap.Git, partFile(opts.Dir, snap.Parts, protocol.AgentMovePartBundle), "kaji/fallback")
	if !errors.Is(err, ErrMoveBranchDiverged) {
		t.Fatalf("err = %v, want ErrMoveBranchDiverged", err)
	}
	if got := mustGit(t, dst, "rev-parse", "feature/x"); got != before {
		t.Fatal("a refused move changed the destination branch")
	}
}

func TestExtractUntrackedTarStaysInsideTheCheckout(t *testing.T) {
	ctx := context.Background()
	svc := NewService()
	_, src, _ := moveRepos(t)
	writeFile(t, filepath.Join(src, "ok.txt"), "ok")
	if err := os.Symlink("/etc/hosts", filepath.Join(src, "abs-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside", filepath.Join(src, "escape-link")); err != nil {
		t.Fatal(err)
	}
	opts := defaultMoveOptions(t)
	snap, err := svc.BuildMoveSnapshot(ctx, src, opts)
	if err != nil || len(snap.Blockers) > 0 {
		t.Fatalf("snapshot %+v, %v", snap.Blockers, err)
	}
	root := t.TempDir()
	skipped, err := svc.ApplyMoveChanges(ctx, root, "", partFile(opts.Dir, snap.Parts, protocol.AgentMovePartUntracked))
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 2 {
		t.Fatalf("skipped %+v, want both escaping symlinks", skipped)
	}
	if b, err := os.ReadFile(filepath.Join(root, "ok.txt")); err != nil || string(b) != "ok" {
		t.Fatalf("ok.txt = %q, %v", b, err)
	}
}

func TestSameRemote(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"git@github.com:org/repo.git", "https://github.com/org/repo", true},
		{"ssh://git@GitHub.com/org/repo.git", "git@github.com:org/repo", true},
		{"https://github.com/org/repo/", "https://user@github.com/org/repo.git", true},
		{"https://github.com/org/repo", "https://github.com/org/other", false},
		{"/srv/git/origin.git", "/srv/git/origin", true},
		{"file:///srv/git/origin.git", "/srv/git/origin", true},
		{"", "", false},
	} {
		if got := SameRemote(tc.a, tc.b); got != tc.want {
			t.Errorf("SameRemote(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
