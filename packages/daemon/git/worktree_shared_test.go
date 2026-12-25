//go:build !js

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// sharedFixture is a main checkout with ignored node_modules/.venv/.env and a linked worktree on feat/shared.
type sharedFixture struct {
	main string
	wt   string
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newSharedFixture(t *testing.T) sharedFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	f := sharedFixture{main: filepath.Join(root, "shop"), wt: filepath.Join(root, "shop-feat")}
	must := func(_ string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(f.main, "README.md"), "# shop\n")
	writeFile(t, filepath.Join(f.main, ".gitignore"), "node_modules/\n.venv\n.env\n*.db\n*.log\ndist/\noutside\n")
	must(runGit(ctx, f.main, "init", "-b", "main"))
	must(runGit(ctx, f.main, "config", "user.email", "test@kaji.dev"))
	must(runGit(ctx, f.main, "config", "user.name", "Kaji Test"))
	must(runGit(ctx, f.main, "add", "."))
	must(runGit(ctx, f.main, "commit", "-m", "initial"))
	writeFile(t, filepath.Join(f.main, "node_modules", "left-pad", "index.js"), "module.exports = 1\n")
	writeFile(t, filepath.Join(f.main, ".venv", "pyvenv.cfg"), "home = /usr/bin\n")
	writeFile(t, filepath.Join(f.main, ".env"), "API_URL=https://api.example.test\n")
	writeFile(t, filepath.Join(f.main, "notes", "todo.md"), "untracked, not ignored\n")
	must(runGit(ctx, f.main, "worktree", "add", "-b", "feat/shared", f.wt))
	return f
}

func TestSafeRelativePath(t *testing.T) {
	for raw, want := range map[string]string{
		"node_modules":           "node_modules",
		"./packages/app/.venv/":  "packages/app/.venv",
		"/node_modules":          "node_modules",
		`packages\web\.next`:     "packages/web/.next",
		"../outside":             "",
		"a/../../b":              "",
		"C:/Windows":             "",
		"   ":                    "",
		"packages/./web/.turbo/": "packages/web/.turbo",
	} {
		got, ok := safeRelativePath(raw)
		if ok != (want != "") || got != want {
			t.Errorf("safeRelativePath(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
}

func TestLinkSharedDirectoriesRules(t *testing.T) {
	f := newSharedFixture(t)
	ctx := context.Background()
	svc := NewService()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(f.main, "outside")); err != nil {
		t.Fatal(err)
	}
	// A real directory the worktree already has is never replaced.
	writeFile(t, filepath.Join(f.wt, ".venv", "own.txt"), "mine\n")

	entries := []string{"node_modules", ".venv", "notes", "missing", "../escape", "README.md", "outside", "node_modules/"}
	got := svc.LinkSharedDirectories(ctx, f.main, f.wt, entries)
	want := []protocol.WorktreeSharedDirectory{
		{Path: "node_modules", Linked: true},
		{Path: ".venv", Reason: protocol.SharedDirSkipExists},
		{Path: "notes", Reason: protocol.SharedDirSkipNotIgnored},
		{Path: "missing", Reason: protocol.SharedDirSkipMissing},
		{Path: "../escape", Reason: protocol.SharedDirSkipUnsafe},
		{Path: "README.md", Reason: protocol.SharedDirSkipNotDirectory},
		{Path: "outside", Reason: protocol.SharedDirSkipUnsafe},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("LinkSharedDirectories =\n%+v\nwant\n%+v", got, want)
	}
	if _, err := os.Stat(filepath.Join(f.wt, "node_modules", "left-pad", "index.js")); err != nil {
		t.Fatalf("expected node_modules to resolve through the link: %v", err)
	}
	// "node_modules/" only matches directories; the link is excluded so the worktree stays clean.
	if out, err := runGit(ctx, f.wt, "status", "--porcelain"); err != nil || strings.TrimSpace(out) != "" {
		t.Fatalf("expected the shared link to stay out of git status, got %q err=%v", out, err)
	}
	if out, _ := runGit(ctx, f.wt, "status", "--porcelain", "--", "node_modules"); strings.TrimSpace(out) != "" {
		t.Fatalf("shared link shows up in git status: %q", out)
	}

	// Linking again is idempotent.
	again := svc.LinkSharedDirectories(ctx, f.main, f.wt, []string{"node_modules"})
	if len(again) != 1 || !again[0].Linked {
		t.Fatalf("expected the existing link to be reported as linked, got %+v", again)
	}
	links, err := svc.sharedLinks(ctx, f.wt, f.main)
	if err != nil || len(links) != 1 || links[0].Rel != "node_modules" {
		t.Fatalf("sharedLinks = %+v err=%v", links, err)
	}
}

func TestRemoveWorktreeNeverReachesSharedTargets(t *testing.T) {
	f := newSharedFixture(t)
	ctx := context.Background()
	svc := NewService()
	svc.LinkSharedDirectories(ctx, f.main, f.wt, []string{"node_modules"})
	// An untracked file makes the plain removal fail; the link must be back afterwards.
	writeFile(t, filepath.Join(f.wt, "scratch.txt"), "draft\n")
	if err := svc.RemoveWorktree(ctx, f.main, f.wt, false); err == nil {
		t.Fatal("expected git to refuse removing a worktree with untracked files")
	}
	if !isSharedLinkTo(filepath.Join(f.wt, "node_modules"), filepath.Join(f.main, "node_modules")) {
		t.Fatal("expected the shared link restored after a refused removal")
	}
	if err := svc.RemoveWorktree(ctx, f.main, f.wt, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.wt); !os.IsNotExist(err) {
		t.Fatalf("expected the worktree removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(f.main, "node_modules", "left-pad", "index.js")); err != nil {
		t.Fatalf("forced removal reached the shared target: %v", err)
	}
}

// A removal may be cut short while git still looks for work that would be lost, so finishing it looks again unless it is forced.
func TestFinishWorktreeRemovalKeepsWork(t *testing.T) {
	r := newTestRepo(t)
	r.write(".gitignore", "build/\n")
	r.write("a.txt", "a\n")
	r.write("b.txt", "b\n")
	r.commitAll("files")
	for _, tc := range []struct {
		name   string
		change func(dir string)
		force  bool
		kept   bool
	}{
		{"new file, nothing deleted yet", func(dir string) { r.writeIn(dir, "draft.txt", "mine\n") }, false, true},
		{"changed file, another deleted", func(dir string) { r.writeIn(dir, "a.txt", "mine\n"); _ = os.Remove(filepath.Join(dir, "b.txt")) }, false, true},
		{"changed file, forced", func(dir string) { r.writeIn(dir, "a.txt", "mine\n") }, true, false},
		{"only build output left", func(dir string) {
			r.writeIn(dir, "build/out.o", "o\n")
			for _, name := range []string{".gitignore", "a.txt"} {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}, false, false},
		{"git's file is gone", func(dir string) { _ = os.Remove(filepath.Join(dir, ".git")) }, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(r.root, "wt")
			_ = os.RemoveAll(dir)
			r.git("worktree", "prune")
			r.git("worktree", "add", "--detach", dir)
			tc.change(dir)
			err := r.svc.FinishWorktreeRemoval(r.ctx, r.dir, dir, tc.force)
			var partial *PartialRemovalError
			if tc.kept != errors.As(err, &partial) || !tc.kept && err != nil {
				t.Fatalf("error = %v", err)
			}
			if _, statErr := os.Stat(dir); tc.kept != (statErr == nil) {
				t.Fatalf("the worktree: %v", statErr)
			}
		})
	}
}

// What a removal that broke off left becomes the worktree it was: on its branch, with the deleted files back and the ones that stayed untouched.
func TestRestorePartialWorktree(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	r.write("docs/b.txt", "b\n")
	r.commitAll("files")
	r.git("branch", "feat")
	dir, other := filepath.Join(r.root, "wt"), filepath.Join(r.root, "other", "wt")
	breakOff := func(t *testing.T) (record string) {
		t.Helper()
		_ = os.RemoveAll(dir)
		_ = os.RemoveAll(other)
		r.git("worktree", "prune")
		r.git("worktree", "add", dir, "feat")
		r.writeIn(dir, "docs/b.txt", "mine\n")
		r.writeIn(dir, "draft.txt", "new\n")
		if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
			t.Fatal(err)
		}
		if record = worktreeRecord(dir); record == "" {
			t.Fatal("the worktree has no record")
		}
		return record
	}
	for name, lose := range map[string]func(record string) error{
		"git still knows it":     func(string) error { return nil },
		"git dropped its record": os.RemoveAll,
		"git's file is gone":     func(string) error { return os.Remove(filepath.Join(dir, ".git")) },
		"both are gone": func(record string) error {
			return errors.Join(os.RemoveAll(record), os.Remove(filepath.Join(dir, ".git")))
		},
		"its record is another's": func(record string) error {
			err := os.RemoveAll(record)
			r.git("worktree", "add", "-B", "other", other)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := lose(breakOff(t)); err != nil {
				t.Fatal(err)
			}
			if err := r.svc.RestorePartialWorktree(r.ctx, r.dir, "feat", "main", dir); err != nil {
				t.Fatal(err)
			}
			if got := r.gitIn(dir, "status", "--porcelain"); got != "M docs/b.txt\n?? draft.txt" || r.svc.CurrentBranch(r.ctx, dir) != "feat" {
				t.Fatalf("on %q with the status %q", r.svc.CurrentBranch(r.ctx, dir), got)
			}
			if _, err := os.Stat(other); err == nil && (r.svc.CurrentBranch(r.ctx, other) != "other" || r.gitIn(other, "status", "--porcelain") != "") {
				t.Fatal("the restore changed another worktree")
			}
			if left, _ := filepath.Glob(filepath.Join(r.root, ".kaji-restore-*")); len(left) != 0 {
				t.Fatalf("the restore left %v", left)
			}
			if err := r.svc.RemoveWorktree(r.ctx, r.dir, dir, true); err != nil {
				t.Fatalf("git does not remove the restored worktree: %v", err)
			}
		})
	}

	if err := os.RemoveAll(breakOff(t)); err != nil {
		t.Fatal(err)
	}
	r.git("worktree", "add", other, "feat")
	if err := r.svc.RestorePartialWorktree(r.ctx, r.dir, "feat", "main", dir); err == nil || !strings.Contains(err.Error(), "branch feat is already checked out") {
		t.Fatalf("restoring a branch another worktree has: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "docs", "b.txt")); err != nil || string(b) != "mine\n" {
		t.Fatalf("a refused restore touched the files: %q, %v", b, err)
	}
	if err := r.svc.RestorePartialWorktree(r.ctx, r.dir, "feat", "main", r.dir); err == nil {
		t.Fatal("the main checkout counts as a worktree")
	}
}

func TestArchiveWorktreeToleratesSharedLinksAndRefusesAtRiskFiles(t *testing.T) {
	f := newSharedFixture(t)
	ctx := context.Background()
	svc := NewService()
	svc.LinkSharedDirectories(ctx, f.main, f.wt, []string{"node_modules"})
	// A link left untracked by an older version (no exclude entry) is still not dirty.
	excludePath := filepath.Join(f.main, ".git", "info", "exclude")
	if err := os.WriteFile(excludePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := svc.dirtyIgnoringSharedLinks(ctx, f.wt, f.main); err != nil || dirty {
		t.Fatalf("shared link counted as dirty: dirty=%v err=%v", dirty, err)
	}

	writeFile(t, filepath.Join(f.wt, ".env"), "API_URL=http://localhost:4000\n")
	_, err := svc.ArchiveWorktree(ctx, f.main, "feat/shared", false)
	var atRisk *protocol.AtRiskLocalFilesError
	if !errors.As(err, &atRisk) || atRisk.Files.Total != 1 || atRisk.Files.Unsaved[0] != ".env" {
		t.Fatalf("expected an at-risk refusal naming .env, got %v", err)
	}
	if _, err := os.Stat(f.wt); err != nil {
		t.Fatalf("refused archive removed the worktree: %v", err)
	}

	// The same content as the main checkout is a saved copy.
	writeFile(t, filepath.Join(f.wt, ".env"), "API_URL=https://api.example.test\n")
	res, err := svc.ArchiveWorktree(ctx, f.main, "feat/shared", false)
	if err != nil || !res.RemovedDirectory {
		t.Fatalf("expected archive to succeed, got %+v err=%v", res, err)
	}
	if _, err := os.Stat(filepath.Join(f.main, "node_modules", "left-pad", "index.js")); err != nil {
		t.Fatalf("archive reached the shared target: %v", err)
	}
}

func TestAtRiskLocalFilesClassification(t *testing.T) {
	f := newSharedFixture(t)
	ctx := context.Background()
	writeFile(t, filepath.Join(f.main, "local.db"), "same rows\n")
	writeFile(t, filepath.Join(f.wt, "local.db"), "same rows\n")
	writeFile(t, filepath.Join(f.wt, ".env"), "API_URL=http://localhost:4000\n")
	writeFile(t, filepath.Join(f.wt, "data", "fresh.db"), "new rows\n")
	writeFile(t, filepath.Join(f.wt, "node_modules", "dep", "index.js"), "regenerable\n")
	writeFile(t, filepath.Join(f.wt, "dist", "app.js"), "built\n")
	writeFile(t, filepath.Join(f.wt, "debug.log"), "disposable\n")
	writeFile(t, filepath.Join(f.main, "sized.db"), "aaaa\n")
	writeFile(t, filepath.Join(f.wt, "sized.db"), "bbbb\n")
	for _, dir := range []string{f.wt, filepath.Join(f.wt, "sub")} {
		writeFile(t, filepath.Join(dir, ".kaji", "uploads", ".gitignore"), "*\n")
		writeFile(t, filepath.Join(dir, ".kaji", "uploads", "shot.png"), "an attachment\n")
	}

	got := NewService().AtRiskLocalFiles(ctx, f.wt, f.main)
	// data/ holds only ignored files, so git lists the whole directory.
	want := []string{".env", "sized.db", "data/"}
	if got.Unknown || got.Total != len(want) || !slices.Equal(got.Unsaved, want) {
		t.Fatalf("AtRiskLocalFiles = %+v, want unsaved %v", got, want)
	}
	if !got.Risky() || !slices.Equal(got.Sample(2), want[:2]) {
		t.Fatalf("unexpected sample %v", got.Sample(2))
	}

	// Without a main checkout every ignored file is at risk.
	if none := NewService().atRiskLocalFiles(ctx, f.wt, "", defaultAtRiskBudget); none.Total != 4 {
		t.Fatalf("expected every ignored file at risk without a main checkout, got %+v", none)
	}
}

func TestAtRiskLocalFilesBudgetsMakeResultUnknown(t *testing.T) {
	f := newSharedFixture(t)
	ctx := context.Background()
	for i := range 5 {
		writeFile(t, filepath.Join(f.wt, "dumps", string(rune('a'+i))+".db"), "rows\n")
	}
	writeFile(t, filepath.Join(f.wt, "big.db"), strings.Repeat("x", 2048))
	writeFile(t, filepath.Join(f.main, "big.db"), strings.Repeat("x", 2048))
	cases := map[string]atRiskBudget{
		"entries":   {Deadline: 8 * time.Second, MaxPaths: 5000, MaxEntries: 2, MaxBytes: 32 << 20, MaxFileBytes: 4 << 20},
		"paths":     {Deadline: 8 * time.Second, MaxPaths: 1, MaxEntries: 1000, MaxBytes: 32 << 20, MaxFileBytes: 4 << 20},
		"bytes":     {Deadline: 8 * time.Second, MaxPaths: 5000, MaxEntries: 1000, MaxBytes: 1024, MaxFileBytes: 4 << 20},
		"file size": {Deadline: 8 * time.Second, MaxPaths: 5000, MaxEntries: 1000, MaxBytes: 32 << 20, MaxFileBytes: 1024},
		"deadline":  {Deadline: time.Nanosecond, MaxPaths: 5000, MaxEntries: 1000, MaxBytes: 32 << 20, MaxFileBytes: 4 << 20},
	}
	for name, budget := range cases {
		got := NewService().atRiskLocalFiles(ctx, f.wt, f.main, budget)
		if !got.Unknown || !got.Risky() {
			t.Errorf("%s budget: expected an unknown result, got %+v", name, got)
		}
	}
	full := NewService().atRiskLocalFiles(ctx, f.wt, f.main, defaultAtRiskBudget)
	if full.Unknown || full.Total != 1 || full.Unsaved[0] != "dumps/" {
		t.Fatalf("expected the dumps directory at risk and big.db saved, got %+v", full)
	}
}

func TestFinishWorktreeRemovalLeavesARepository(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	r.commitAll("files")
	if err := r.svc.FinishWorktreeRemoval(r.ctx, r.dir, r.dir, true); err == nil {
		t.Fatal("the main checkout counts as a worktree")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
}
