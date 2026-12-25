//go:build !js

package git

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPathsAreNotPatterns names files whose names git would read as a pattern that matches others.
func TestPathsAreNotPatterns(t *testing.T) {
	r := newTestRepo(t)
	r.write("a1.txt", "one\n")
	r.write("[a]1.txt", "one\n")
	r.commitAll("files")
	edit := func() {
		r.write("a1.txt", "edited\n")
		r.write("[a]1.txt", "edited\n")
		r.write("z9.txt", "new\n")
		r.write("[z]9.txt", "new\n")
	}
	edit()
	named := []string{"[a]1.txt", "[z]9.txt"}
	if err := r.svc.Stage(r.ctx, r.dir, named); err != nil {
		t.Fatal(err)
	}
	if got := r.git("diff", "--cached", "--name-only"); got != "[a]1.txt\n[z]9.txt" {
		t.Fatalf("staged %q", got)
	}
	r.git("add", "-A")
	if err := r.svc.Unstage(r.ctx, r.dir, named); err != nil {
		t.Fatal(err)
	}
	if got := r.git("diff", "--cached", "--name-only"); got != "a1.txt\nz9.txt" {
		t.Fatalf("still staged %q", got)
	}
	r.git("reset", "-q")
	if err := r.svc.Discard(r.ctx, r.dir, named); err != nil {
		t.Fatal(err)
	}
	if got := r.git("status", "--porcelain"); got != "M a1.txt\n?? z9.txt" {
		t.Fatalf("status after discarding %v: %q", named, got)
	}
}

func TestDiscardFoldersAndWrongNames(t *testing.T) {
	r := newTestRepo(t)
	r.write("sub/s.txt", "one\n")
	r.commitAll("sub")
	r.write("app.txt", "edited\n")
	r.write("sub/s.txt", "edited\n")
	r.write("sub/new.txt", "new\n")
	before := r.git("status", "--porcelain")
	if err := r.svc.Discard(r.ctx, r.dir, []string{"app.txt", "sub", "nope.txt"}); err == nil || !strings.Contains(err.Error(), "nope.txt") {
		t.Fatalf("discard with a wrong name = %v", err)
	}
	if got := r.git("status", "--porcelain"); got != before {
		t.Fatalf("a wrong name discarded the others: %q, want %q", got, before)
	}
	if err := r.svc.Discard(r.ctx, r.dir, []string{"sub"}); err != nil {
		t.Fatal(err)
	}
	if got := r.git("status", "--porcelain"); got != "M app.txt" {
		t.Fatalf("status after discarding sub: %q", got)
	}
	// A clean checkout has nothing to discard, which is no error for all of it.
	for range 2 {
		if err := r.svc.Discard(r.ctx, r.dir, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.git("status", "--porcelain"); got != "" {
		t.Fatalf("status after discarding everything: %q", got)
	}
}

func TestRepositoryWithoutCommits(t *testing.T) {
	r := &testRepo{t: t, dir: t.TempDir(), ctx: t.Context(), svc: NewService()}
	r.git("init", "-q", "-b", "main")
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		r.write(name, "line\n")
	}
	r.git("add", "a.txt", "b.txt")
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); st.Additions != 3 || st.StagedCount != 2 || st.Untracked != 1 {
		t.Fatalf("status = %+v, want +3", st)
	}
	r.git("rm", "-q", "--cached", "a.txt", "b.txt")
	if err := r.svc.Discard(r.ctx, r.dir, nil); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(r.dir); len(entries) != 1 {
		t.Fatalf("untracked files left: %v", entries)
	}
}

// TestUnusualFileNames checks that names git would quote and escape come back as they are.
func TestUnusualFileNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such names")
	}
	const name = "日 本\t\"x\".txt"
	r := newTestRepo(t)
	r.write(name, "one\n")
	r.commitAll("file")
	r.git("checkout", "-q", "-b", "feat")
	r.write(name, "feat\n")
	r.commitAll("feat")
	if d, err := r.svc.BranchDiff(r.ctx, r.dir, "main"); err != nil || len(d.Files) != 1 || d.Files[0] != (DiffStat{Path: name, Change: "M", Additions: 1, Deletions: 1}) {
		t.Fatalf("branch diff = %+v, %v", d.Files, err)
	}
	r.git("checkout", "-q", "main")
	r.write(name, "main\n")
	r.commitAll("main")
	_, err := r.svc.MergeBranch(r.ctx, r.dir, "feat")
	if ce := ToCheckoutError(err); ce == nil || !slices.Equal(ce.ConflictFiles, []string{name}) {
		t.Fatalf("merge conflict = %+v", ce)
	}
	if _, err := runGit(r.ctx, r.dir, "merge", "feat"); err == nil {
		t.Fatal("expected a conflict")
	}
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); !slices.Equal(st.ConflictFiles, []string{name}) || st.Operation != protocol.GitOperationMerge {
		t.Fatalf("status = %+v", st)
	}
	if ce := ToCheckoutError(r.svc.Commit(r.ctx, r.dir, "x")); ce == nil || !slices.Equal(ce.ConflictFiles, []string{name}) {
		t.Fatalf("commit during the conflict = %+v", ce)
	}
	r.git("merge", "--abort")
	// The old name of a staged rename is no change of its own, even one that looks like a status line.
	r.write("? old", "text to recognize\n")
	r.commitAll("old")
	r.git("mv", "? old", "new")
	r.write("日.txt", "x\n")
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); st.StagedCount != 1 || st.ModifiedCount != 0 || st.Untracked != 1 {
		t.Fatalf("status of a rename = %+v", st)
	}
	r.git("reset", "-q", "--hard")
	r.write("日.txt", "x\n")
	if d, err := r.svc.PendingCommitDiff(r.ctx, r.dir); err != nil || len(d.Files) != 1 || d.Files[0].Path != "日.txt" || !strings.Contains(d.Patch, "+x") {
		t.Fatalf("pending diff = %+v, %v", d, err)
	}
	if pc := r.svc.PromptContext(r.ctx, r.dir, ""); len(pc.Files) != 1 || pc.Files[0].Path != "日.txt" {
		t.Fatalf("prompt context = %+v", pc)
	}
}

func TestBranchesLeaveOutADetachedHead(t *testing.T) {
	r := newTestRepo(t)
	r.git("branch", "feat/x")
	r.git("tag", "feat/x")
	r.git("checkout", "-q", "--detach")
	if got, err := r.svc.Branches(r.ctx, r.dir); err != nil || !slices.Equal(got, []string{"feat/x", "main"}) {
		t.Fatalf("branches = %q, %v", got, err)
	}
}

func TestDiffSaysWhatItCouldNotFollow(t *testing.T) {
	r := newTestRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.write("gone.txt", "x\n")
	r.commitAll("feat")
	r.git("rm", "-q", "gone.txt")
	r.write("app.txt", "edited\n")
	for _, mode := range []protocol.CheckoutDiffMode{"Staged", "bogus"} {
		if _, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: mode}); err == nil || !strings.Contains(err.Error(), string(mode)) {
			t.Fatalf("mode %q = %v, want an error", mode, err)
		}
	}
	for _, c := range []struct {
		dir     string
		opts    DiffOptions
		problem string
		files   int
	}{
		{r.dir, DiffOptions{}, "", 2},
		{r.dir, DiffOptions{Paths: []string{"app.txt"}}, "", 1},
		{r.dir, DiffOptions{Mode: protocol.DiffModeStaged, Paths: []string{"app.txt"}}, "", 0},
		{r.dir, DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "main", Paths: []string{"app.txt"}}, "", 0},
		{r.dir, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "main", Paths: []string{"gone.txt"}}, "", 0},
		{r.dir, DiffOptions{Paths: []string{"app.txt", "nope"}}, "nope", 1},
		// The changes still show, for a workspace whose base branch was deleted.
		{r.dir, DiffOptions{Mode: protocol.DiffModeAll, BaseRef: "nope"}, "nope", 2},
		{r.dir, DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: "nope"}, "nope", 0},
		{t.TempDir(), DiffOptions{}, "not a git repository", 0},
	} {
		resp, err := r.svc.DiffWithOptions(r.ctx, c.dir, c.opts)
		if err != nil || len(resp.Files) != c.files || (resp.Problem == "") != (c.problem == "") || !strings.Contains(resp.Problem, c.problem) {
			t.Fatalf("diff %+v = %d files, problem %q, %v; want %d, %q", c.opts, len(resp.Files), resp.Problem, err, c.files, c.problem)
		}
	}
	if _, err := r.svc.CommitDiff(r.ctx, r.dir, "HEAD", "nope", ""); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("commit diff of an unknown file = %v", err)
	}
}

func TestResetRestackKeepsUntrackedFiles(t *testing.T) {
	r := restackRepo(t)
	rs, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r.git("reset", "-q", "--soft", rs.MergeBase)
	r.git("rm", "-q", "--cached", "greet_test.go")
	r.write(".gitignore", "greet_test.go\n")
	r.git("add", ".gitignore")
	r.git("commit", "-q", "-m", "without the test")
	if rs, err = r.svc.VerifyRestack(r.ctx, rs); err != nil {
		t.Fatal(err)
	}
	r.write("greet_test.go", "my own text\n")
	head := r.git("rev-parse", "HEAD")
	if err := r.svc.ResetRestack(r.ctx, rs); err == nil || !strings.Contains(err.Error(), "greet_test.go") {
		t.Fatalf("reset over an untracked file = %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(r.dir, "greet_test.go")); string(got) != "my own text\n" || r.git("rev-parse", "HEAD") != head {
		t.Fatalf("the refused reset left %q", got)
	}
	if err := os.Remove(filepath.Join(r.dir, "greet_test.go")); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.ResetRestack(r.ctx, rs); err != nil || r.git("rev-parse", "HEAD") != rs.OldHead {
		t.Fatalf("reset = %v", err)
	}
}

func TestPageLimit(t *testing.T) {
	for _, c := range [][2]int{{0, 30}, {-1, 30}, {1, 1}, {100, 100}, {150, 100}} {
		if got := pageLimit(c[0], 30, 100); got != c[1] {
			t.Errorf("pageLimit(%d) = %d, want %d", c[0], got, c[1])
		}
	}
}

// TestDiffPathsAreFromTheRoot checks that a diff names files from the repository root wherever it is asked for, and takes a name written another way.
func TestDiffPathsAreFromTheRoot(t *testing.T) {
	r := newTestRepo(t)
	r.write("sub/s.txt", "one\n")
	r.commitAll("sub")
	r.write("sub/s.txt", "edited\n")
	r.write("sub/newsub.txt", "new\n")
	r.write("un.txt", "new\n")
	sub := filepath.Join(r.dir, "sub")
	all := []string{"sub/newsub.txt", "sub/s.txt", "un.txt"}
	for _, dir := range []string{r.dir, sub} {
		for _, c := range []struct {
			paths, want []string
			problem     string
		}{
			{nil, all, ""},
			{[]string{"./sub/s.txt"}, []string{"sub/s.txt"}, ""},
			{[]string{"./sub//newsub.txt"}, []string{"sub/newsub.txt"}, ""},
			{[]string{"sub/../un.txt"}, []string{"un.txt"}, ""},
			{[]string{"sub/newsub.txt", "un.txt"}, []string{"sub/newsub.txt", "un.txt"}, ""},
			{[]string{"./sub/"}, []string{"sub/newsub.txt", "sub/s.txt"}, ""},
			{[]string{"."}, all, ""},
			{[]string{"s.txt"}, nil, "no such file: s.txt"},
			{[]string{"../un.txt"}, nil, "no such file: ../un.txt"},
		} {
			resp, err := r.svc.DiffWithOptions(r.ctx, dir, DiffOptions{Paths: c.paths})
			var got []string
			for _, f := range resp.Files {
				got = append(got, f.Path)
			}
			slices.Sort(got)
			if err != nil || !slices.Equal(got, c.want) || !strings.Contains(resp.Problem, c.problem) || (resp.Problem == "") != (c.problem == "") {
				t.Errorf("diff of %q in %s = %q, problem %q, %v; want %q, %q", c.paths, dir, got, resp.Problem, err, c.want, c.problem)
			}
			if resp.Cwd != dir {
				t.Errorf("diff in %s answers for %s", dir, resp.Cwd)
			}
		}
	}
	for dir, want := range map[string]string{r.dir: "", sub: "sub"} {
		if st := r.svc.LocalStatus(r.ctx, dir, ""); !st.IsGitRepo || st.Dir != want {
			t.Errorf("status in %s has the folder %q, want %q", dir, st.Dir, want)
		}
	}
	raw, err := r.svc.FileVersion(r.ctx, sub, "sub/newsub.txt", blobID([]byte("new\n")), 1<<20)
	if err != nil || string(raw) != "new\n" {
		t.Fatalf("version of a file below the root = %q, %v", raw, err)
	}
	if d, err := r.svc.CommitDiff(r.ctx, r.dir, "HEAD", "./sub/s.txt", ""); err != nil || len(d.Files) != 1 {
		t.Fatalf("commit diff of ./sub/s.txt = %+v, %v", d.Files, err)
	}
}

// TestResetRestackOverTrackedNames has a file of the old head stand in the way under the same name although git tracks what is there.
func TestResetRestackOverTrackedNames(t *testing.T) {
	r := restackRepo(t)
	r.write("mod", "a file\n")
	r.write("Readme", "text\n")
	r.commitAll("feat: files")
	rs, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r.git("rm", "-q", "mod")
	r.git("mv", "Readme", "README")
	r.write("mod/a", "in a folder\n")
	r.write(".gitignore", "*.log\n")
	r.commitAll("feat: other names")
	if rs, err = r.svc.VerifyRestack(r.ctx, rs); err != nil || rs.Status != protocol.RestackMismatch {
		t.Fatalf("restack = %+v, %v", rs, err)
	}
	r.write("mod/mine.log", "my own text\n")
	if err := r.svc.ResetRestack(r.ctx, rs); err == nil || !strings.Contains(err.Error(), "does not track: mod/mine.log;") {
		t.Fatalf("reset over an ignored file in the folder = %v", err)
	}
	if err := os.Remove(filepath.Join(r.dir, "mod", "mine.log")); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.ResetRestack(r.ctx, rs); err != nil {
		t.Fatal(err)
	}
	if r.git("rev-parse", "HEAD") != rs.OldHead || r.git("status", "--porcelain") != "" {
		t.Fatalf("after the reset HEAD is %s, status %q", r.git("rev-parse", "HEAD"), r.git("status", "--porcelain"))
	}
}
