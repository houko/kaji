//go:build !js

package git

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteRepo is a clone whose origin a second clone, other, can push to, as a teammate would.
type remoteRepo struct {
	*testRepo
	origin string
	other  string
}

func newRemoteRepo(t *testing.T) remoteRepo {
	t.Helper()
	r := remoteRepo{testRepo: newTestRepo(t)}
	r.origin = filepath.Join(r.root, "origin.git")
	r.other = filepath.Join(r.root, "other")
	r.gitIn(r.root, "init", "-q", "--bare", "-b", "main", r.origin)
	r.git("remote", "add", "origin", r.origin)
	r.git("push", "-q", "-u", "origin", "main")
	r.gitIn(r.root, "clone", "-q", r.origin, r.other)
	r.gitIn(r.other, "config", "user.email", "teammate@kaji.dev")
	r.gitIn(r.other, "config", "user.name", "Teammate")
	r.gitIn(r.other, "config", "commit.gpgsign", "false")
	return r
}

// pushFromOther commits file on branch in the other clone, pushes it and returns the commit.
func (r remoteRepo) pushFromOther(branch, file string) string {
	r.t.Helper()
	r.gitIn(r.other, "checkout", "-q", "-B", branch)
	r.writeIn(r.other, file, file+"\n")
	r.gitIn(r.other, "add", "-A")
	r.gitIn(r.other, "commit", "-q", "-m", "add "+file)
	r.gitIn(r.other, "push", "-q", "origin", branch)
	return r.gitIn(r.other, "rev-parse", "HEAD")
}

// branchOff creates a worktree on branch off base and returns its directory and head.
func (r remoteRepo) branchOff(branch, base string) (string, string) {
	r.t.Helper()
	res, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: r.dir, Branch: branch, BaseBranch: base})
	if err != nil {
		r.t.Fatal(err)
	}
	if res.BaseBranch != base {
		r.t.Fatalf("base branch = %q, want %q", res.BaseBranch, base)
	}
	return res.Path, r.gitIn(res.Path, "rev-parse", "HEAD")
}

func TestNewWorktreeStartsFromOriginsBase(t *testing.T) {
	r := newRemoteRepo(t)
	stale := r.git("rev-parse", "main")
	r.pushFromOther("unrelated", "unrelated.txt")
	r.gitIn(r.other, "checkout", "-q", "main")
	latest := r.pushFromOther("main", "merged.txt")

	dir, head := r.branchOff("feat/fresh", "main")
	if head != latest {
		t.Fatalf("worktree head = %s, want origin's %s (local main is %s)", head, latest, stale)
	}
	if got := r.git("rev-parse", "main"); got != stale {
		t.Fatalf("local main moved from %s to %s", stale, got)
	}
	if _, err := runGit(r.ctx, dir, "rev-parse", "--verify", "--quiet", "@{upstream}"); err == nil {
		t.Fatal("the new branch must not track the base branch")
	}
	if r.svc.refExists(r.ctx, r.dir, "refs/remotes/origin/unrelated") {
		t.Fatal("only the base branch should be fetched")
	}
}

func TestNewWorktreeFromBaseOnlyOnOrigin(t *testing.T) {
	r := newRemoteRepo(t)
	latest := r.pushFromOther("develop", "develop.txt")
	if _, head := r.branchOff("feat/develop", "develop"); head != latest {
		t.Fatalf("worktree head = %s, want origin's develop %s", head, latest)
	}
	if localBranchExists(r.ctx, r.dir, "develop") {
		t.Fatal("branching off origin's branch must not create it locally")
	}
}

func TestNewWorktreeKeepsUnpushedLocalBase(t *testing.T) {
	r := newRemoteRepo(t)
	r.write("local.txt", "local\n")
	r.commitAll("unpushed commit")
	local := r.git("rev-parse", "main")
	if _, head := r.branchOff("feat/ahead", "main"); head != local {
		t.Fatalf("local main is ahead: worktree head = %s, want %s", head, local)
	}
	r.pushFromOther("main", "merged.txt")
	if _, head := r.branchOff("feat/diverged", "main"); head != local {
		t.Fatalf("local main diverged: worktree head = %s, want %s", head, local)
	}
}

// TestWorktreeStartLeavesOtherRevisionsAlone covers starts that need no fetch: the remote does not exist, so a fetch would be logged.
func TestWorktreeStartLeavesOtherRevisionsAlone(t *testing.T) {
	r := newTestRepo(t)
	r.git("tag", "v1")
	r.git("branch", "feat/existing")
	head := r.git("rev-parse", "HEAD")
	if got := r.svc.WorktreeStart(r.ctx, r.dir, "feat/x", "main"); got != "main" {
		t.Fatalf("without a remote the start = %q, want main", got)
	}
	r.git("remote", "add", "origin", filepath.Join(r.root, "missing.git"))
	r.git("update-ref", "refs/remotes/origin/HEAD", head)
	log := &strings.Builder{}
	r.svc.Log = textLogger(log)
	for _, base := range []string{"", "HEAD", "v1", head, "refs/heads/main"} {
		if got := r.svc.WorktreeStart(r.ctx, r.dir, "feat/x", base); got != base {
			t.Errorf("start for base %q = %q", base, got)
		}
	}
	if got := r.svc.WorktreeStart(r.ctx, r.dir, "feat/existing", "main"); got != "main" {
		t.Errorf("start of an existing branch = %q", got)
	}
	if log.Len() > 0 {
		t.Errorf("fetched although no fetch is needed: %s", log)
	}
}

func TestNewWorktreeWithoutReachableOrigin(t *testing.T) {
	r := newRemoteRepo(t)
	r.git("remote", "set-url", "origin", filepath.Join(r.root, "missing.git"))
	log := &strings.Builder{}
	r.svc.Log = textLogger(log)
	if _, head := r.branchOff("feat/offline", "main"); head != r.git("rev-parse", "main") {
		t.Fatalf("worktree head = %s, want the local main", head)
	}
	if !strings.Contains(log.String(), "base=main") {
		t.Fatalf("the failed fetch was not logged: %q", log)
	}
}

// TestNewWorktreeDoesNotWaitForSilentOrigin covers a remote that accepts the connection and never answers: ssh keeps git's output open after git is killed.
func TestNewWorktreeDoesNotWaitForSilentOrigin(t *testing.T) {
	t.Parallel()
	r := newRemoteRepo(t)
	args := filepath.Join(r.root, "ssh-args")
	r.git("remote", "set-url", "origin", "ssh://git@example.invalid/repo.git")
	r.git("config", "core.sshCommand", writeScript(t, `case " $* " in *" -G "*) exit 0 ;; esac # git asks which ssh this is
printf '%s\n' "$@" > '`+args+`'
exec sleep 40`))
	started := time.Now()
	if _, head := r.branchOff("feat/silent", "main"); head != r.git("rev-parse", "main") {
		t.Fatalf("worktree head = %s, want the local main", head)
	}
	if took := time.Since(started); took < branchFetchTimeout || took > 3*branchFetchTimeout {
		t.Fatalf("creating the worktree took %s, want about %s", took, branchFetchTimeout)
	}
	if b, err := os.ReadFile(args); err != nil || !slices.Contains(strings.Split(string(b), "\n"), "BatchMode=yes") {
		t.Fatalf("ssh arguments = %q (%v), want BatchMode=yes", b, err)
	}
}

func TestFetchBranchNeverAsksForCredentials(t *testing.T) {
	r := newRemoteRepo(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	asked := filepath.Join(r.root, "asked")
	askpass := writeScript(t, "echo asked >> '"+asked+"'\necho secret")
	t.Setenv("GIT_ASKPASS", askpass)
	t.Setenv("SSH_ASKPASS", askpass)
	r.git("config", "core.askPass", askpass)
	r.git("config", "credential.helper", "")
	r.git("remote", "set-url", "origin", srv.URL+"/repo.git")
	if err := r.svc.FetchBranch(r.ctx, r.dir, "main"); err == nil {
		t.Fatal("a remote that wants credentials should fail the fetch")
	}
	if requests.Load() == 0 {
		t.Fatal("the fetch never reached the remote")
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Fatalf("git asked for credentials (%v)", err)
	}
}

func TestConcurrentWorktreesShareOneFetch(t *testing.T) {
	r := newRemoteRepo(t)
	linked, _ := r.branchOff("feat/linked", "main")
	latest := r.pushFromOther("main", "merged.txt")
	fetches := filepath.Join(r.root, "fetches")
	r.git("config", "remote.origin.uploadpack", writeScript(t, "echo fetch >> '"+fetches+"'\nsleep 3\nexec git upload-pack \"$@\""))

	var wg sync.WaitGroup
	for i := range 3 {
		wg.Go(func() {
			dir, err := r.svc.CreateWorktree(r.ctx, r.dir, fmt.Sprintf("feat/lane-%d", i), "main", "")
			if err != nil {
				t.Error(err)
				return
			}
			if head, err := revParse(r.ctx, dir, "HEAD"); err != nil || head != latest {
				t.Errorf("lane %d head = %s (%v), want %s", i, head, err, latest)
			}
		})
	}
	wg.Go(func() {
		if err := r.svc.FetchBranch(r.ctx, linked, "main"); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if b, err := os.ReadFile(fetches); err != nil || strings.Count(string(b), "fetch") != 1 {
		t.Fatalf("fetches = %q (%v), want one", b, err)
	}
}

// TestBranchComparisonsIgnoreStaleLocalBase covers a branch rebased onto origin/main while the local main is behind: the commits it took from origin are not its own.
func TestBranchComparisonsIgnoreStaleLocalBase(t *testing.T) {
	r := newRemoteRepo(t)
	r.git("checkout", "-q", "-b", "feat/own")
	r.write("own.txt", "own\n")
	r.commitAll("own commit")
	latest := r.pushFromOther("main", "merged.txt")
	if err := r.svc.FetchBranch(r.ctx, r.dir, "main"); err != nil {
		t.Fatal(err)
	}
	r.git("rebase", "-q", "origin/main")
	checkOwn := func(want string) {
		t.Helper()
		for _, mode := range []protocol.CheckoutDiffMode{protocol.DiffModeBranchBase, protocol.DiffModeAll} {
			files, err := r.svc.Diff(r.ctx, r.dir, mode, "main")
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 || files[0].Path != "own.txt" {
				t.Errorf("%s diff = %+v, want own.txt alone", mode, files)
			}
		}
		meta, err := r.svc.BranchDiff(r.ctx, r.dir, "main")
		if err != nil {
			t.Fatal(err)
		}
		if len(meta.Files) != 1 || meta.Files[0].Path != "own.txt" || strings.Contains(meta.Patch, "merged.txt") {
			t.Errorf("branch diff = %+v, want own.txt alone", meta)
		}
		if pc := r.svc.PromptContext(r.ctx, r.dir, "main"); pc.MergeBase != want || len(pc.Files) != 1 || pc.Files[0].Path != "own.txt" {
			t.Errorf("prompt context = %+v, want merge base %s and own.txt alone", pc, want)
		}
		rs, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if rs.MergeBase != want || rs.OldCommits != 1 {
			t.Errorf("restack = %+v, want merge base %s and one commit", rs, want)
		}
		if done, err := r.svc.VerifyRestack(r.ctx, rs); err != nil || done.NewCommits != 1 {
			t.Errorf("verified restack = %+v (%v), want one commit", done, err)
		}
	}
	checkOwn(latest)

	// The local base is the newer one when it has commits origin lacks and the branch builds on them.
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--ff-only", "origin/main")
	r.write("local.txt", "local\n")
	r.commitAll("unpushed commit")
	r.git("rebase", "-q", "main", "feat/own")
	checkOwn(r.git("rev-parse", "main"))
}

func textLogger(w *strings.Builder) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }

// writeScript writes an executable shell script and returns its path.
func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
