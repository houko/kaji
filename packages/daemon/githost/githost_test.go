//go:build !js

package githost

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeT(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture is a repository with a linked worktree, next to a file and a repository no request may reach.
type fixture struct {
	s                           *Service
	ctx                         context.Context
	base, repo, linked, outside string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	base := t.TempDir()
	// Git names the other worktrees by their real path, which on macOS is not that of the temporary directory.
	real, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{ctx: t.Context(), base: base, repo: filepath.Join(base, "repos", "app"), linked: filepath.Join(real, "repos", "app-fix"), outside: filepath.Join(base, "private")}
	writeT(t, filepath.Join(f.repo, "a.txt"), "one\n")
	gitT(t, f.repo, "init", "-q", "-b", "main")
	gitT(t, f.repo, "add", ".")
	gitT(t, f.repo, "commit", "-qm", "first")
	gitT(t, f.repo, "worktree", "add", "-q", f.linked, "-b", "fix")
	writeT(t, filepath.Join(f.outside, "secret.txt"), "secret\n")
	gitT(t, f.outside, "init", "-q")
	f.s = New(func(id string) (string, error) {
		if id != "ws" {
			return "", errors.New("workspace not found")
		}
		return f.repo, nil
	})
	t.Cleanup(f.s.Close)
	return f
}

func (f fixture) run(req protocol.GitHostRunRequest) (stdout, stderr string, code int, err error) {
	if req.WorkspaceID == "" {
		req.WorkspaceID = "ws"
	}
	if req.Program == "" {
		req.Program = "git"
	}
	if req.RunID == "" {
		req.RunID = "run"
	}
	var out, errOut bytes.Buffer
	part, err := f.s.Run(f.ctx, "client", req)
	for {
		if err != nil {
			return "", "", -1, err
		}
		data, unpackErr := protocol.UnpackGitHostOutput(part.Stdout, part.Packed)
		if unpackErr != nil {
			return "", "", -1, unpackErr
		}
		out.Write(data)
		errOut.Write(part.Stderr)
		if part.Error != "" {
			return out.String(), errOut.String(), -1, errors.New(part.Error)
		}
		if part.Done {
			return out.String(), errOut.String(), part.ExitCode, nil
		}
		part, err = f.s.Read(f.ctx, "client", req.RunID)
	}
}

func (f fixture) file(op protocol.GitHostFileOp, path string, data ...byte) (protocol.GitHostFileResponse, error) {
	return f.s.File(f.ctx, "client", protocol.GitHostFileRequest{WorkspaceID: "ws", Op: op, Path: path, Data: data, Mode: 0o755})
}

func TestRunGit(t *testing.T) {
	f := newFixture(t)
	out, _, code, err := f.run(protocol.GitHostRunRequest{Args: []string{"-C", f.linked, "log", "--format=%s"}})
	if err != nil || code != 0 || out != "first\n" {
		t.Fatalf("log in a linked worktree = %q, %d, %v", out, code, err)
	}
	_, stderr, code, err := f.run(protocol.GitHostRunRequest{Args: []string{"rev-parse", "--verify", "missing"}})
	if err != nil || code != 128 || stderr == "" {
		t.Fatalf("a failing command = %q, %d, %v", stderr, code, err)
	}
	out, _, _, err = f.run(protocol.GitHostRunRequest{Args: []string{"hash-object", "--stdin"}, Stdin: []byte("one\n")})
	if err != nil || strings.TrimSpace(out) != gitT(t, f.repo, "rev-parse", "HEAD:a.txt") {
		t.Fatalf("standard input = %q, %v", out, err)
	}
	path, err := f.file(protocol.GitHostLookPath, "git")
	if err != nil || !filepath.IsAbs(path.Path) {
		t.Fatalf("look path = %+v, %v", path, err)
	}
	if _, _, code, err := f.run(protocol.GitHostRunRequest{Program: path.Path, Args: []string{"status"}}); err != nil || code != 0 {
		t.Fatalf("the program by its path: %d, %v", code, err)
	}
	if _, _, _, err := f.run(protocol.GitHostRunRequest{WorkspaceID: "other", Args: []string{"status"}}); err == nil {
		t.Fatal("an unknown workspace ran a command")
	}
}

// TestCommandPolicy lists commands a Git view runs, and ones that would run other programs or leave the repository.
func TestCommandPolicy(t *testing.T) {
	f := newFixture(t)
	sc, err := openScope(f.ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{
		"--no-optional-locks status --porcelain=v2 --branch -z",
		"bisect start", "bisect good HEAD", "bisect reset",
		"rebase --interactive --no-autostash HEAD~1", "rebase --abort",
		"commit --file - --amend", "commit -F -", "commit --allow-empty -m note",
		"apply --cached --whitespace=nowarn -", "blame --porcelain HEAD -- a.txt",
		"config --get user.name", "config --path --get commit.template", "show-ref --verify --quiet refs/heads/main", "diff --text", "config --local user.name Name", "config --file " + f.repo + "/.gitmodules --get-regexp x",
		"diff --no-color -- a.txt", "diff HEAD~1 HEAD", "worktree add --quiet -b new " + filepath.Join(f.base, "repos", "app-new") + " HEAD",
		"-C " + f.linked + " merge --ff-only main", "lfs ls-files", "submodule update --init", "stash push --include-untracked",
	} {
		if args == "apply --cached --whitespace=nowarn -" {
			args = "apply --cached --whitespace=nowarn"
		}
		if _, err := checkRun(sc, "git", protocol.GitHostRunRequest{Args: strings.Fields(args)}); err != nil {
			t.Errorf("git %s: %v", args, err)
		}
	}
	for _, args := range []string{
		"", "clone x", "daemon", "archive HEAD", "filter-branch", "difftool", "mergetool", "config --global user.name x", "config core.fsmonitor x", "config --local alias.x !sh", "config --edit",
		"-c core.fsmonitor=x status", "--git-dir=" + f.outside + "/.git log", "--exec-path=/tmp status", "--work-tree / status",
		"-C " + f.outside + " log", "-C ../../private log", "bisect run sh", "submodule foreach ls", "rebase -x ls HEAD~1", "rebase -ix ls HEAD~1", "rebase --exec=ls HEAD~1", "rebase --exe ls HEAD~1",
		"fetch --upload-pack=ls origin", "fetch --upload-p ls origin", "push --receive-pack=ls origin", "diff --no-index a b", "diff --ext-diff", "diff " + f.outside + "/secret.txt a.txt", "diff -- ../../private/secret.txt a.txt",
		"log --output=/tmp/x", "commit -F " + f.outside + "/secret.txt", "commit --file=" + f.outside + "/secret.txt", "commit -aF" + f.outside + "/secret.txt", "hash-object -w " + f.outside + "/secret.txt", "apply x.patch", "format-patch HEAD~1",
		"add --pathspec-from-file=/tmp/x", "blame --contents /tmp/x a.txt", "worktree add " + f.base + "/elsewhere", "worktree add ../../elsewhere", "worktree move a b", "grep -O x",
	} {
		if _, err := checkRun(sc, "git", protocol.GitHostRunRequest{Args: strings.Fields(args)}); err == nil {
			t.Errorf("git %s was allowed", args)
		}
	}
	for args, allowed := range map[string]bool{
		"pr list --repo o/r --state open --limit 50 --json number": true,
		"pr create --title -x --body --web --draft":                true,
		"pr merge 1":               false,
		"api user":                 false,
		"auth token":               false,
		"pr view 1 --web":          false,
		"repo create n --source /": false,
		"repo create n --private --source " + f.repo + " --remote origin": true,
	} {
		if _, err := checkRun(sc, "gh", protocol.GitHostRunRequest{Args: strings.Fields(args)}); (err == nil) != allowed {
			t.Errorf("gh %s: %v", args, err)
		}
	}
	for _, name := range []string{"sh", "/bin/sh", filepath.Join(f.repo, "git"), "gitk", ""} {
		if _, _, err := program(name); err == nil {
			t.Errorf("program %q was allowed", name)
		}
	}
}

func TestEnvironment(t *testing.T) {
	f := newFixture(t)
	temp, err := f.file(protocol.GitHostMkdirTemp, "onegit-rebase-*")
	if err != nil {
		t.Fatal(err)
	}
	// An interactive rebase is planned by a script the client writes.
	editor := filepath.ToSlash(filepath.Join(temp.Path, "editor.sh"))
	if _, err := f.file(protocol.GitHostWrite, filepath.FromSlash(editor), []byte("echo changed > \"$1\"\n")...); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.repo, "config", "user.name", "Test")
	gitT(t, f.repo, "config", "user.email", "test@example.com")
	if _, stderr, code, err := f.run(protocol.GitHostRunRequest{Args: []string{"commit", "--amend"}, Env: []string{"GIT_EDITOR=sh '" + editor + "'"}}); err != nil || code != 0 {
		t.Fatalf("amend = %q, %d, %v", stderr, code, err)
	}
	if got := gitT(t, f.repo, "log", "-1", "--format=%s"); got != "changed" {
		t.Fatalf("subject = %q", got)
	}
	for _, env := range []string{"GIT_DIR=/tmp", "GIT_SSH_COMMAND=ls", "PATH=/tmp", "GIT_EDITOR=ls", "GIT_EDITOR=sh '/tmp/x.sh'", "GIT_EDITOR=sh '" + temp.Path + "/a' ; ls '" + temp.Path + "/b'", "GIT_EDITOR=sh '" + temp.Path + "/../x'"} {
		if _, _, _, err := f.run(protocol.GitHostRunRequest{Args: []string{"status"}, Env: []string{env}}); err == nil {
			t.Errorf("%s was allowed", env)
		}
	}
	f.s.ReleaseClient("client")
	if _, err := os.Stat(temp.Path); !os.IsNotExist(err) {
		t.Fatalf("the temporary directory outlived its client: %v", err)
	}
}

func TestFilesStayInRepository(t *testing.T) {
	f := newFixture(t)
	if resp, err := f.file(protocol.GitHostRead, filepath.Join(f.repo, "a.txt")); err != nil || string(resp.Data) != "one\n" {
		t.Fatalf("read = %q, %v", resp.Data, err)
	}
	if resp, err := f.file(protocol.GitHostRead, filepath.Join(f.repo, ".git", "HEAD")); err != nil || len(resp.Data) == 0 {
		t.Fatalf("read a git file = %q, %v", resp.Data, err)
	}
	if resp, err := f.file(protocol.GitHostStat, filepath.Join(f.linked, ".git")); err != nil || resp.Size == 0 {
		t.Fatalf("stat a linked worktree's .git = %+v, %v", resp, err)
	}
	if resp, err := f.file(protocol.GitHostStat, filepath.Join(f.repo, ".git", "MERGE_HEAD")); err != nil || !resp.NotExist {
		t.Fatalf("a missing file = %+v, %v", resp, err)
	}
	if _, err := f.file(protocol.GitHostWrite, filepath.Join(f.linked, "b.txt"), 'b'); err != nil {
		t.Fatalf("write in a linked worktree: %v", err)
	}
	if _, err := f.file(protocol.GitHostMkdirAll, filepath.Join(f.repo, "dir", "sub")); err != nil {
		t.Fatalf("make a directory: %v", err)
	}

	refused := map[protocol.GitHostFileOp][]string{
		protocol.GitHostRead:      {filepath.Join(f.outside, "secret.txt"), filepath.Join(f.repo, "..", "..", "private", "secret.txt"), "a.txt", f.repo, filepath.Join(f.base, "repos", "app-fix2", "x")},
		protocol.GitHostWrite:     {filepath.Join(f.outside, "new.txt"), filepath.Join(f.repo, ".git", "hooks", "post-commit"), filepath.Join(f.repo, ".git", "config"), filepath.Join(f.linked, ".git"), filepath.Join(f.repo, ".GIT", "config"), filepath.Join(f.repo, "dir", ".git")},
		protocol.GitHostMkdirAll:  {filepath.Join(f.outside, "new"), filepath.Join(f.repo, ".git", "new")},
		protocol.GitHostRemoveAll: {f.repo, filepath.Join(f.repo, "a.txt"), f.outside, os.TempDir()},
		protocol.GitHostMkdirTemp: {"../x-*", "a/b", ""},
		protocol.GitHostLookPath:  {"sh", "../git"},
	}
	if runtime.GOOS != "windows" {
		for name, target := range map[string]string{"link": f.outside, "secret": filepath.Join(f.outside, "secret.txt"), "gitlink": ".git", "conf": ".git/config", "hook": ".git/hooks/new"} {
			if err := os.Symlink(target, filepath.Join(f.repo, name)); err != nil {
				t.Fatal(err)
			}
		}
		refused[protocol.GitHostRead] = append(refused[protocol.GitHostRead], filepath.Join(f.repo, "link", "secret.txt"), filepath.Join(f.repo, "secret"))
		refused[protocol.GitHostWrite] = append(refused[protocol.GitHostWrite], filepath.Join(f.repo, "link", "secret.txt"), filepath.Join(f.repo, "secret"), filepath.Join(f.repo, "gitlink", "config"), filepath.Join(f.repo, "conf"), filepath.Join(f.repo, "hook"))
		if resp, err := f.file(protocol.GitHostReadlink, filepath.Join(f.repo, "conf")); err != nil || resp.Path != ".git/config" {
			t.Fatalf("read a link = %+v, %v", resp, err)
		}
	}
	for op, paths := range refused {
		for _, path := range paths {
			if resp, err := f.file(op, path, 'x'); err == nil {
				t.Errorf("%s %q was allowed: %+v", op, path, resp)
			}
		}
	}
	if data, _ := os.ReadFile(filepath.Join(f.outside, "secret.txt")); string(data) != "secret\n" {
		t.Fatalf("the outside file changed to %q", data)
	}
	if _, err := os.Lstat(filepath.Join(f.repo, ".git", "hooks", "new")); err == nil {
		t.Fatal("a broken link made a hook")
	}
}

// TestForgedWorktree checks that a worktree the repository only claims to have is not reached.
func TestForgedWorktree(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.repo, ".git", "worktrees", "app-fix", "gitdir"), []byte(filepath.Join(f.outside, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.file(protocol.GitHostRead, filepath.Join(f.outside, "secret.txt")); err == nil {
		t.Fatal("a forged worktree was read")
	}
}

func TestLargeOutputArrivesInParts(t *testing.T) {
	f := newFixture(t)
	want := strings.Repeat("0123456789abcdef", 200<<10)
	writeT(t, filepath.Join(f.repo, "big.txt"), want)
	gitT(t, f.repo, "add", ".")
	out, _, code, err := f.run(protocol.GitHostRunRequest{Args: []string{"cat-file", "blob", ":big.txt"}})
	if err != nil || code != 0 || out != want {
		t.Fatalf("%d bytes of %d, %d, %v", len(out), len(want), code, err)
	}
	var data []byte
	for more := true; more; {
		resp, err := f.s.File(f.ctx, "client", protocol.GitHostFileRequest{WorkspaceID: "ws", Op: protocol.GitHostRead, Path: filepath.Join(f.repo, "big.txt"), Offset: int64(len(data))})
		if err != nil {
			t.Fatal(err)
		}
		data, more = append(data, resp.Data...), resp.More
	}
	if string(data) != want {
		t.Fatalf("read %d bytes of %d", len(data), len(want))
	}
}

// TestSlowReaderGetsAllOutput reads slower than a finished command is given to close its pipe, as over a relay. What git left there when it ended must arrive all the same.
func TestSlowReaderGetsAllOutput(t *testing.T) {
	f := newFixture(t)
	want := strings.Repeat("0123456789abcdef", 35<<10)
	writeT(t, filepath.Join(f.repo, "big.txt"), want)
	gitT(t, f.repo, "add", ".")
	part, err := f.s.Run(f.ctx, "client", protocol.GitHostRunRequest{WorkspaceID: "ws", RunID: "run", Program: "git", Args: []string{"cat-file", "blob", ":big.txt"}})
	var got strings.Builder
	for {
		if err != nil || part.Error != "" {
			t.Fatal(err, part.Error)
		}
		data, err := protocol.UnpackGitHostOutput(part.Stdout, part.Packed)
		if err != nil || len(data) > protocol.GitHostPartBytes {
			t.Fatalf("a part of %d bytes, %v", len(data), err)
		}
		got.Write(data)
		if part.Done {
			break
		}
		time.Sleep(killDelay + 500*time.Millisecond)
		part, err = f.s.Read(f.ctx, "client", "run")
		if err != nil {
			t.Fatal(err)
		}
	}
	if part.ExitCode != 0 || got.String() != want {
		t.Fatalf("%d bytes of %d, %d", got.Len(), len(want), part.ExitCode)
	}
}

// TestBackgroundProcessDoesNotHoldCommand has a hook leave a process that keeps the command's output open.
func TestBackgroundProcessDoesNotHoldCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell hook")
	}
	f := newFixture(t)
	gitT(t, f.repo, "config", "user.name", "Test")
	gitT(t, f.repo, "config", "user.email", "test@example.com")
	hook := filepath.Join(f.repo, ".git", "hooks", "post-commit")
	writeT(t, hook, "#!/bin/sh\nsleep 40 &\necho $! > "+filepath.Join(f.base, "pid")+"\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pid, _ := os.ReadFile(filepath.Join(f.base, "pid"))
		_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
	})
	began := time.Now()
	_, stderr, code, err := f.run(protocol.GitHostRunRequest{Args: []string{"commit", "--allow-empty", "-m", "x"}})
	if err != nil || code != 0 {
		t.Fatalf("commit = %q, %d, %v", stderr, code, err)
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Fatalf("the command took %v", took)
	}
}

func TestCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell hook")
	}
	f := newFixture(t)
	pidFile := filepath.Join(f.base, "pid")
	hook := filepath.Join(f.repo, ".git", "hooks", "pre-commit")
	writeT(t, hook, "#!/bin/sh\necho $$ > "+pidFile+"\nexec sleep 60\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, _, err := f.run(protocol.GitHostRunRequest{RunID: "slow", Args: []string{"commit", "--allow-empty", "-m", "x"}})
		done <- err
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if data, _ := os.ReadFile(pidFile); len(data) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the hook did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := f.s.Cancel(f.ctx, "client", "slow"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the command kept running")
	}
	pid, _ := os.ReadFile(pidFile)
	// Git is gone before the hook, so init reaps the hook, and until it does the pid still answers.
	gone := time.Now().Add(10 * time.Second)
	for exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run() == nil {
		if time.Now().After(gone) {
			t.Fatal("the hook outlived the cancelled command")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The cancellation may overtake the request it is for.
	if err := f.s.Cancel(f.ctx, "client", "early"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.run(protocol.GitHostRunRequest{RunID: "early", Args: []string{"status"}}); err == nil {
		t.Fatal("a cancelled command ran")
	}
}
