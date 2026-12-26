//go:build !js

package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func benchGit(b *testing.B, dir string, args ...string) string {
	b.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Bench",
		"GIT_AUTHOR_EMAIL=bench@example.com",
		"GIT_COMMITTER_NAME=Bench",
		"GIT_COMMITTER_EMAIL=bench@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func benchWriteFile(b *testing.B, path, content string) {
	b.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		b.Fatal(err)
	}
}

func setupBenchRepo(b *testing.B, numFiles int) string {
	b.Helper()
	dir := b.TempDir()
	benchGit(b, dir, "init", "-b", "main")
	body := strings.Repeat("package pkg\n\n// line of sample code for benchmark diffing\nfunc Example() int { return 42 }\n", 20)
	for i := range numFiles {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// file %d\n%s", i, body))
	}
	benchGit(b, dir, "add", "-A")
	benchGit(b, dir, "commit", "-m", "initial commit")
	return dir
}

func BenchmarkLocalStatusClean(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		st := svc.LocalStatus(ctx, dir, "")
		if !st.IsGitRepo || st.Dirty {
			b.Fatalf("unexpected status: %+v", st)
		}
	}
}

func BenchmarkLocalStatusDirty(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	for i := range 10 {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// staged change %d\n%s", i, strings.Repeat("var x = 1\n", 40)))
	}
	benchGit(b, dir, "add", "-A")
	for i := 10; i < 20; i++ {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// unstaged change %d\n%s", i, strings.Repeat("var y = 2\n", 40)))
	}
	for i := range 10 {
		benchWriteFile(b, filepath.Join(dir, fmt.Sprintf("untracked_%02d.txt", i)), strings.Repeat("new line\n", 30))
	}
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		st := svc.LocalStatus(ctx, dir, "")
		if !st.IsGitRepo || !st.Dirty || st.StagedCount != 10 || st.ModifiedCount != 10 || st.Untracked != 10 {
			b.Fatalf("unexpected status: %+v", st)
		}
	}
}

func BenchmarkDiffWithOptionsWorkingTree(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	for i := range 15 {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// staged %d\n%s", i, strings.Repeat("func Staged() {}\n", 30)))
	}
	benchGit(b, dir, "add", "-A")
	for i := 15; i < 30; i++ {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// unstaged %d\n%s", i, strings.Repeat("func Unstaged() {}\n", 30)))
	}
	for i := range 10 {
		benchWriteFile(b, filepath.Join(dir, fmt.Sprintf("new_%02d.go", i)), strings.Repeat("package p\n// untracked\n", 20))
	}
	svc := NewService()
	ctx := context.Background()
	opts := DiffOptions{Mode: protocol.DiffModeWorkingTree}
	b.ResetTimer()
	for b.Loop() {
		resp, err := svc.DiffWithOptions(ctx, dir, opts)
		if err != nil || len(resp.Files) != 40 {
			b.Fatalf("got %d files, err=%v", len(resp.Files), err)
		}
	}
}

func BenchmarkDiffWithOptionsBranchBase(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	benchGit(b, dir, "checkout", "-b", "feat/bench")
	for i := range 30 {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// branch change %d\n%s", i, strings.Repeat("func Feature() int { return 7 }\n", 35)))
	}
	benchGit(b, dir, "add", "-A")
	benchGit(b, dir, "commit", "-m", "feature changes")
	svc := NewService()
	ctx := context.Background()
	opts := DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "main"}
	b.ResetTimer()
	for b.Loop() {
		resp, err := svc.DiffWithOptions(ctx, dir, opts)
		if err != nil || len(resp.Files) != 30 {
			b.Fatalf("got %d files, err=%v", len(resp.Files), err)
		}
	}
}

func BenchmarkCommitDiff(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	for i := range 30 {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// commit change %d\n%s", i, strings.Repeat("func Updated() {}\n", 30)))
	}
	benchGit(b, dir, "add", "-A")
	benchGit(b, dir, "commit", "-m", "update 30 files")
	sha := strings.TrimSpace(benchGit(b, dir, "rev-parse", "HEAD"))
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		resp, err := svc.CommitDiff(ctx, dir, sha, "", "")
		if err != nil || len(resp.Files) != 30 {
			b.Fatalf("got %d files, err=%v", len(resp.Files), err)
		}
	}
}

func BenchmarkCommitDiff_Repeated(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	for i := range 30 {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// commit change %d\n%s", i, strings.Repeat("func Updated() {}\n", 30)))
	}
	benchGit(b, dir, "add", "-A")
	benchGit(b, dir, "commit", "-m", "update 30 files")
	sha := strings.TrimSpace(benchGit(b, dir, "rev-parse", "HEAD"))
	svc := NewService()
	ctx := context.Background()
	if _, err := svc.CommitDiff(ctx, dir, sha, "", ""); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		resp, err := svc.CommitDiff(ctx, dir, sha, "", "")
		if err != nil || len(resp.Files) != 30 {
			b.Fatalf("got %d files, err=%v", len(resp.Files), err)
		}
	}
}

func BenchmarkCommitDiff_RepeatedHEAD(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	for i := range 30 {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), fmt.Sprintf("// commit change %d\n%s", i, strings.Repeat("func Updated() {}\n", 30)))
	}
	benchGit(b, dir, "add", "-A")
	benchGit(b, dir, "commit", "-m", "update 30 files")
	svc := NewService()
	ctx := context.Background()
	if _, err := svc.CommitDiff(ctx, dir, "HEAD", "", ""); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		resp, err := svc.CommitDiff(ctx, dir, "HEAD", "", "")
		if err != nil || len(resp.Files) != 30 {
			b.Fatalf("got %d files, err=%v", len(resp.Files), err)
		}
	}
}

func BenchmarkLocalStatus_Concurrent8(b *testing.B) {
	dir := setupBenchRepo(b, 50)
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		var wg sync.WaitGroup
		wg.Add(8)
		for range 8 {
			go func() {
				defer wg.Done()
				st := svc.LocalStatus(ctx, dir, "")
				if !st.IsGitRepo || st.Dirty {
					b.Errorf("unexpected status: %+v", st)
				}
			}()
		}
		wg.Wait()
	}
}

func BenchmarkListWorktrees(b *testing.B) {
	dir := setupBenchRepo(b, 20)
	wtParent := b.TempDir()
	for i := range 5 {
		wt := filepath.Join(wtParent, fmt.Sprintf("wt-%d", i))
		benchGit(b, dir, "worktree", "add", "-b", fmt.Sprintf("feat-%d", i), wt)
	}
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		entries, err := svc.ListWorktrees(ctx, dir)
		if err != nil || len(entries) != 6 {
			b.Fatalf("got %d entries, err=%v", len(entries), err)
		}
	}
}

func BenchmarkWorktreeCleanupState(b *testing.B) {
	dir := setupBenchRepo(b, 30)
	benchGit(b, dir, "checkout", "-b", "feat/cleanup")
	benchWriteFile(b, filepath.Join(dir, "pkg/mod00/file000.go"), "// edited\n")
	benchGit(b, dir, "add", "-A")
	benchGit(b, dir, "commit", "-m", "work")
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		st := svc.WorktreeCleanupState(ctx, dir, "main")
		if !st.Known || st.Unpushed != 1 {
			b.Fatalf("unexpected cleanup state: %+v", st)
		}
	}
}

func BenchmarkPromptContext(b *testing.B) {
	dir := setupBenchRepo(b, 40)
	benchGit(b, dir, "checkout", "-b", "feat/prompt")
	for i := range 10 {
		rel := fmt.Sprintf("pkg/mod%02d/file%03d.go", i%10, i)
		benchWriteFile(b, filepath.Join(dir, rel), "// updated\n")
	}
	benchGit(b, dir, "add", "-A")
	benchGit(b, dir, "commit", "-m", "branch work")
	for i := range 5 {
		benchWriteFile(b, filepath.Join(dir, fmt.Sprintf("extra_%d.txt", i)), "hello\n")
	}
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		pc := svc.PromptContext(ctx, dir, "")
		if pc.Branch != "feat/prompt" || len(pc.Files) != 15 {
			b.Fatalf("unexpected prompt context: %+v", pc)
		}
	}
}

func BenchmarkRepoMetadataLookups(b *testing.B) {
	dir := setupBenchRepo(b, 10)
	sub := filepath.Join(dir, "pkg", "mod00")
	svc := NewService()
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if !svc.IsGitRepo(ctx, sub) {
			b.Fatal("expected git repo")
		}
		if _, err := svc.RepoRoot(ctx, sub); err != nil {
			b.Fatal(err)
		}
		if _, ok := svc.MainRepoRoot(ctx, sub); !ok {
			b.Fatal("expected main repo root")
		}
		if svc.DirInRepo(ctx, sub) != "pkg/mod00" {
			b.Fatal("unexpected dir in repo")
		}
	}
}

func BenchmarkIsRegenerableDirName(b *testing.B) {
	names := []string{"src", "packages", "internal", "node_modules", "dist", "cmd", "vendor", "docs", ".next", "utils"}
	b.ResetTimer()
	for b.Loop() {
		hits := 0
		for _, n := range names {
			if IsRegenerableDirName(n) {
				hits++
			}
		}
		if hits != 4 {
			b.Fatalf("hits = %d", hits)
		}
	}
}

func TestRepoLayoutCacheInvalidatesOnRepoChange(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	sub := filepath.Join(parent, "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	svc := NewService()
	if svc.IsGitRepo(ctx, sub) {
		t.Fatal("expected non-repo before git init")
	}
	if _, err := runGit(ctx, parent, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if !svc.IsGitRepo(ctx, sub) {
		t.Fatal("expected repo after parent git init")
	}
	if got := svc.DirInRepo(ctx, sub); got != "nested" {
		t.Fatalf("DirInRepo = %q, want nested", got)
	}
	// Initializing a nested repo inside sub must immediately invalidate cached layout for sub.
	if _, err := runGit(ctx, sub, "init", "-b", "dev"); err != nil {
		t.Fatal(err)
	}
	if got := svc.DirInRepo(ctx, sub); got != "" {
		t.Fatalf("DirInRepo after nested git init = %q, want empty", got)
	}
	if got := svc.DefaultBranch(ctx, sub); got != "dev" {
		t.Fatalf("DefaultBranch after nested git init = %q, want dev", got)
	}
	// Removing .git from sub falls back to parent repo immediately.
	if err := os.RemoveAll(filepath.Join(sub, ".git")); err != nil {
		t.Fatal(err)
	}
	if got := svc.DirInRepo(ctx, sub); got != "nested" {
		t.Fatalf("DirInRepo after removing nested .git = %q, want nested", got)
	}
}

func TestCommitDiffCacheCoherenceAndImmutability(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	testGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	testGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "first commit")
	sha1 := testGit("rev-parse", "HEAD")

	svc := NewService()
	r1, err := svc.CommitDiff(ctx, dir, sha1, "", "")
	if err != nil || r1.Sha != sha1 || len(r1.Files) != 1 || r1.Files[0].Path != "a.go" {
		t.Fatalf("first CommitDiff: %+v err=%v", r1, err)
	}
	// Mutate caller's returned slice and verify cache is unaffected.
	r1.Files[0].Path = "MUTATED"
	r1Again, err := svc.CommitDiff(ctx, dir, sha1, "", "")
	if err != nil || len(r1Again.Files) != 1 || r1Again.Files[0].Path != "a.go" {
		t.Fatalf("cached CommitDiff mutated: %+v err=%v", r1Again, err)
	}

	// Querying by HEAD resolves to sha1, then advancing HEAD must immediately reflect sha2.
	rHead1, err := svc.CommitDiff(ctx, dir, "HEAD", "", "")
	if err != nil || rHead1.Sha != sha1 {
		t.Fatalf("HEAD CommitDiff before new commit: %+v err=%v", rHead1, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "second commit")
	sha2 := testGit("rev-parse", "HEAD")

	rHead2, err := svc.CommitDiff(ctx, dir, "HEAD", "", "")
	if err != nil || rHead2.Sha != sha2 || len(rHead2.Files) != 1 || rHead2.Files[0].Path != "b.go" {
		t.Fatalf("HEAD CommitDiff after new commit: %+v err=%v", rHead2, err)
	}

	// Modifying .gitattributes must invalidate cached CommitDiff immediately.
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("b.go linguist-generated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rAttr, err := svc.CommitDiff(ctx, dir, sha2, "", "")
	if err != nil || len(rAttr.Files) != 1 || !rAttr.Files[0].Generated {
		t.Fatalf("CommitDiff after .gitattributes edit: %+v err=%v", rAttr, err)
	}

	// Unknown 40-char hex SHA must still fail.
	if _, err := svc.CommitDiff(ctx, dir, strings.Repeat("a", 40), "", ""); err == nil {
		t.Fatal("expected error for unknown 40-char hex sha")
	}
}

func TestSingleflightConcurrentCoalescing(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	testGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	testGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "init")
	sha := testGit("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(5)
		go func() {
			defer wg.Done()
			st := svc.LocalStatus(ctx, dir, "")
			if !st.IsGitRepo || !st.Dirty {
				t.Errorf("LocalStatus = %+v", st)
			}
		}()
		go func() {
			defer wg.Done()
			resp, err := svc.DiffWithOptions(ctx, dir, DiffOptions{Mode: protocol.DiffModeWorkingTree})
			if err != nil || len(resp.Files) != 2 {
				t.Errorf("DiffWithOptions = %d files, err=%v", len(resp.Files), err)
			}
			// Mutate returned slice to verify no shared backing array races.
			if len(resp.Files) > 0 {
				resp.Files[0].Path = "mutated"
			}
		}()
		go func() {
			defer wg.Done()
			wts, err := svc.ListWorktrees(ctx, dir)
			if err != nil || len(wts) != 1 {
				t.Errorf("ListWorktrees = %d, err=%v", len(wts), err)
			}
			if len(wts) > 0 {
				wts[0].Path = "mutated"
			}
		}()
		go func() {
			defer wg.Done()
			cs := svc.WorktreeCleanupState(ctx, dir, "main")
			if !cs.Known {
				t.Errorf("WorktreeCleanupState = %+v", cs)
			}
		}()
		go func() {
			defer wg.Done()
			cd, err := svc.CommitDiff(ctx, dir, sha, "", "")
			if err != nil || len(cd.Files) != 1 {
				t.Errorf("CommitDiff = %d, err=%v", len(cd.Files), err)
			}
			if len(cd.Files) > 0 {
				cd.Files[0].Path = "mutated"
			}
		}()
	}
	wg.Wait()
}

func TestDirectWorktreesParityAndCoherence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	testGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	testGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "init")

	wtParent := t.TempDir()
	wt1 := filepath.Join(wtParent, "wt-1")
	wt2 := filepath.Join(wtParent, "wt-2")
	testGit("worktree", "add", "-b", "feat/one", wt1)
	testGit("worktree", "add", "--detach", wt2)

	svc := NewService()
	layout, ok := svc.repoLayout(ctx, dir)
	if !ok {
		t.Fatal("expected repoLayout")
	}
	direct, ok := readDirectWorktrees(layout)
	if !ok {
		t.Fatal("expected readDirectWorktrees to succeed")
	}
	// Compare against raw git worktree list --porcelain.
	out, err := runGit(ctx, layout.topLevel, "--no-optional-locks", "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	var viaGit []protocol.WorktreeEntry
	var cur *protocol.WorktreeEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			if len(viaGit) == 0 {
				cur.Main = true
			}
			viaGit = append(viaGit, *cur)
		}
		cur = nil
	}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &protocol.WorktreeEntry{Path: strings.TrimPrefix(line, "worktree ")}
		case cur != nil && strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case cur != nil && strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case cur != nil && line == "bare":
			cur.Bare = true
		}
	}
	flush()
	if len(direct) != len(viaGit) {
		t.Fatalf("worktrees count = %d, want %d\ndirect=%+v\ngit=%+v", len(direct), len(viaGit), direct, viaGit)
	}
	for i := range direct {
		if direct[i] != viaGit[i] {
			t.Fatalf("worktree[%d] = %+v, want %+v", i, direct[i], viaGit[i])
		}
	}
	// Removing a worktree must immediately reflect in ListWorktrees.
	testGit("worktree", "remove", "--force", wt2)
	after, err := svc.ListWorktrees(ctx, dir)
	if err != nil || len(after) != 2 {
		t.Fatalf("ListWorktrees after remove = %+v, err=%v", after, err)
	}
}

func TestMergeBaseCacheAndGitAttributesCoherence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	testGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	testGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "c1")
	c1 := testGit("rev-parse", "HEAD")

	testGit("checkout", "-b", "feat/x")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n// edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "c2")

	svc := NewService()
	pc1 := svc.PromptContext(ctx, dir, "main")
	if pc1.MergeBase != c1 {
		t.Fatalf("MergeBase = %q, want %q", pc1.MergeBase, c1)
	}
	// Advance main to a new commit and merge it into feat/x -> MergeBase must update immediately.
	testGit("checkout", "main")
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte("package m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "m1")
	m1 := testGit("rev-parse", "HEAD")
	testGit("checkout", "feat/x")
	testGit("merge", "--no-edit", "main")

	pc2 := svc.PromptContext(ctx, dir, "main")
	if pc2.MergeBase != m1 {
		t.Fatalf("MergeBase after advancing main = %q, want %q", pc2.MergeBase, m1)
	}

	// Verify DiffWithOptionsWorkingTree immediately picks up a newly added .gitattributes.
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n// working tree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d1, err := svc.DiffWithOptions(ctx, dir, DiffOptions{Mode: protocol.DiffModeWorkingTree})
	if err != nil || len(d1.Files) != 1 || d1.Files[0].Generated {
		t.Fatalf("before .gitattributes: %+v err=%v", d1.Files, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("a.go linguist-generated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d2, err := svc.DiffWithOptions(ctx, dir, DiffOptions{Mode: protocol.DiffModeWorkingTree})
	if err != nil {
		t.Fatal(err)
	}
	var foundA bool
	for _, f := range d2.Files {
		if f.Path == "a.go" {
			foundA = true
			if !f.Generated {
				t.Fatalf("expected a.go marked generated after adding .gitattributes: %+v", f)
			}
		}
	}
	if !foundA {
		t.Fatalf("missing a.go in diff: %+v", d2.Files)
	}
}

func TestBranchDiffCacheCoherenceAndImmutability(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	testGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	testGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "c1")

	testGit("checkout", "-b", "feat/cache")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n// feat 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "feat 1")

	svc := NewService()
	opts := DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "main"}
	r1, err := svc.DiffWithOptions(ctx, dir, opts)
	if err != nil || len(r1.Files) != 1 || r1.Files[0].Path != "a.go" || r1.Files[0].Generated {
		t.Fatalf("first branch diff: %+v err=%v", r1, err)
	}
	// Mutating caller's slice must not affect cached entry.
	r1.Files[0].Path = "MUTATED"
	r2, err := svc.DiffWithOptions(ctx, dir, opts)
	if err != nil || len(r2.Files) != 1 || r2.Files[0].Path != "a.go" {
		t.Fatalf("cached branch diff mutated: %+v err=%v", r2, err)
	}

	// Adding a new commit must immediately invalidate cached branch diff.
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit("add", "-A")
	testGit("commit", "-m", "feat 2")
	r3, err := svc.DiffWithOptions(ctx, dir, opts)
	if err != nil || len(r3.Files) != 2 {
		t.Fatalf("after second commit: got %d files, err=%v", len(r3.Files), err)
	}

	// Editing .gitattributes must immediately reflect in cached branch diff.
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("b.go linguist-generated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r4, err := svc.DiffWithOptions(ctx, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	var bGen bool
	for _, f := range r4.Files {
		if f.Path == "b.go" {
			bGen = f.Generated
		}
	}
	if !bGen {
		t.Fatalf("expected b.go marked generated after .gitattributes edit: %+v", r4.Files)
	}
}
