//go:build !js

package files

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Kaji", "GIT_AUTHOR_EMAIL=kaji@example.com", "GIT_COMMITTER_NAME=Kaji", "GIT_COMMITTER_EMAIL=kaji@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// commitFiles makes a repository whose only commit has the named files, each holding its own name.
func commitFiles(t *testing.T, names ...string) string {
	t.Helper()
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	for _, name := range names {
		writeFile(t, filepath.Join(repo, name), name+"\n")
	}
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "initial")
	return repo
}

// marks lists root/rel as "name=mark" pairs in the tree's order.
func marks(t *testing.T, svc *Service, root, rel string) string {
	t.Helper()
	entries, err := svc.List(root, rel)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name + "=" + e.GitState
	}
	return strings.Join(out, " | ")
}

func TestListMarksNamesGitWouldQuote(t *testing.T) {
	repo := commitFiles(t, "clean.txt", "说明.md", "release notes.md", "旧 名字.txt")
	writeFile(t, filepath.Join(repo, "说明.md"), "changed\n")
	writeFile(t, filepath.Join(repo, "release notes.md"), "changed\n")
	runGit(t, repo, "mv", "旧 名字.txt", "新 名字.txt")
	writeFile(t, filepath.Join(repo, "新 文件夹", "草稿.md"), "new\n")

	svc := NewService()
	if got, want := marks(t, svc, repo, ""), "新 文件夹=? | clean.txt= | release notes.md=M | 新 名字.txt=R | 说明.md=M"; got != want {
		t.Fatalf("root:\n got %s\nwant %s", got, want)
	}
	if got, want := marks(t, svc, repo, "新 文件夹"), "草稿.md=?"; got != want {
		t.Fatalf("new folder: got %s, want %s", got, want)
	}
}

// A workspace can be a folder of a repository: Git names its files from the repository's root.
func TestListMarksWorkspaceBelowRepositoryRoot(t *testing.T) {
	repo := commitFiles(t, "main.go", "README.md", "apps/网站/main.go", "apps/网站/README.md", "apps/网站/pages/home.go")
	writeFile(t, filepath.Join(repo, "main.go"), "changed\n")
	writeFile(t, filepath.Join(repo, "apps", "网站", "README.md"), "changed\n")
	if err := os.Remove(filepath.Join(repo, "apps", "网站", "pages", "home.go")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "apps", "网站", "pages", "about.go"), "new\n")

	root := filepath.Join(repo, "apps", "网站")
	if got, want := marks(t, NewService(), root, ""), "pages=M | main.go= | README.md=M"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestListMergesFoldersThatOnlyHoldAFolder(t *testing.T) {
	repo := commitFiles(t, "src/main/java/App.java", "docs/guide/intro.md", "docs/index.md", "old/gone.md", "old/kept/a.md")
	writeFile(t, filepath.Join(repo, "src", "main", "java", "App.java"), "changed\n")
	writeFile(t, filepath.Join(repo, "web", "node_modules", "pkg", "index.js"), "hidden\n")
	writeFile(t, filepath.Join(repo, "web", "app", "main.js"), "new\n")
	if err := os.Remove(filepath.Join(repo, "old", "gone.md")); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if got, want := marks(t, svc, repo, ""), "docs= | old/kept=D | src/main/java=M | web/app=?"; got != want {
		t.Fatalf("root:\n got %s\nwant %s", got, want)
	}
	entries, err := svc.List(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	if e := entries[2]; e.Path != "src/main/java" || !e.IsDir {
		t.Fatalf("merged entry = %+v, want the innermost folder", e)
	}
	if got, want := marks(t, svc, repo, "src"), "main/java=M"; got != want {
		t.Fatalf("src: got %s, want %s", got, want)
	}
	if got, want := marks(t, svc, repo, "src/main/java"), "App.java=M"; got != want {
		t.Fatalf("src/main/java: got %s, want %s", got, want)
	}
}

// countGit puts a git on PATH that logs every status before it runs the real one, which waits while the hold file exists, and returns how many statuses ran so far and that file's path.
func countGit(t *testing.T) (statuses func() int, hold string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script on PATH")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	hold = filepath.Join(dir, "hold")
	script := "#!/bin/sh\nif [ \"$1\" = status ]; then echo x >>'" + log + "'; while [ -e '" + hold + "' ]; do sleep 0.02; done; fi\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "x")
	}, hold
}

func TestListingsShareOneGitStatus(t *testing.T) {
	var names []string
	for i := range 20 {
		names = append(names, "dir"+strconv.Itoa(i)+"/a.txt")
	}
	repo := commitFiles(t, names...)
	statuses, _ := countGit(t)
	svc := NewService()
	for i := range 20 {
		if _, err := svc.List(repo, "dir"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if n := statuses(); n != 1 {
		t.Fatalf("20 listings ran git status %d times, want 1", n)
	}
}

func TestChangesInvalidateGitStatus(t *testing.T) {
	repo := commitFiles(t, "apps/web/a.txt", "b.txt")
	web := filepath.Join(repo, "apps", "web")
	svc := NewService()
	if got := marks(t, svc, web, ""); got != "a.txt=" {
		t.Fatalf("clean: %s", got)
	}

	// What the service itself writes shows at once, in a workspace inside the written one too.
	if err := svc.Write(repo, "apps/web/a.txt", "changed\n"); err != nil {
		t.Fatal(err)
	}
	if got := marks(t, svc, web, ""); got != "a.txt=M" {
		t.Fatalf("after a write: %s", got)
	}
	if _, err := svc.CreateEntry(web, "", "new.txt", "file"); err != nil {
		t.Fatal(err)
	}
	if got := marks(t, svc, web, ""); got != "a.txt=M | new.txt=?" {
		t.Fatalf("after a create: %s", got)
	}

	// What Git changes shows once the daemon says so.
	runGit(t, repo, "add", "-A")
	svc.InvalidateGitStatus(repo)
	if got := marks(t, svc, web, ""); got != "a.txt=M | new.txt=A" {
		t.Fatalf("after staging: %s", got)
	}
}

// Attachments are no part of the project: "commit all" must not take them along, and a worktree with nothing else in it counts as clean.
func TestAttachmentsStayOutOfGit(t *testing.T) {
	repo := commitFiles(t, "apps/web/a.txt")
	web := filepath.Join(repo, "apps", "web")
	svc := NewService()
	for _, name := range []string{"one.txt", "two.txt"} {
		if err := svc.WriteBytes(web, protocol.AttachmentUploadPath(name), []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	status := func() string {
		out, err := exec.Command("git", "-C", repo, "status", "--porcelain", "--untracked-files=all").CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	if got := status(); got != "" {
		t.Fatalf("attachments show in git: %s", got)
	}

	// Every other file still does.
	if err := svc.WriteBytes(web, ".kaji/notes.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != "?? apps/web/.kaji/notes.txt\n" {
		t.Fatalf("status: %q", got)
	}
}

// A status that started before a change must not answer a listing made after it.
func TestInvalidateGitStatusDuringARead(t *testing.T) {
	repo := commitFiles(t, "a.txt")
	statuses, hold := countGit(t)
	writeFile(t, hold, "")
	svc := NewService()
	list := func() chan error {
		done := make(chan error, 1)
		go func() { _, err := svc.List(repo, ""); done <- err }()
		return done
	}
	waitStatuses := func(want int) {
		t.Helper()
		for deadline := time.Now().Add(8 * time.Second); statuses() < want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("git status ran %d times, want %d", statuses(), want)
			}
		}
	}
	before := list()
	waitStatuses(1)
	svc.InvalidateGitStatus(repo)
	after := list()
	waitStatuses(2)
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan error{before, after} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
