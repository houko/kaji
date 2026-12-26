//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The fake gh answers only once a second workspace asks too, so workspaces read one after another get no pull request.
func TestReadCheckoutsAtOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	bin, met := t.TempDir(), t.TempDir()
	script := strings.ReplaceAll(`#!/bin/sh
[ "$1 $2" = "pr view" ] || exit 1
: > "MET/$$"
n=0
while [ "$(ls "MET" | wc -l)" -lt 2 ]; do
  n=$((n+1)); [ $n -gt 60 ] && exit 1
  sleep 0.05
done
printf '{"number":9,"title":"%s","state":"OPEN","headRefName":"x","baseRefName":"main"}' "$(basename "$PWD")"
`, "MET", met)
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := t.TempDir()
	var list []protocol.Workspace
	for i := range 2 {
		name := fmt.Sprintf("task-%d", i)
		dir := filepath.Join(root, name)
		for _, args := range [][]string{{"init", "-q", "-b", name, dir}, {"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@kaji.local", "commit", "-q", "--allow-empty", "-m", "initial"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %s (%v)", args, out, err)
			}
		}
		list = append(list, protocol.Workspace{ID: name, Cwd: dir, BaseBranch: "main"})
	}
	(&Daemon{git: git.NewService()}).readCheckouts(context.Background(), list)
	for _, w := range list {
		st := w.CheckoutStatus
		if st == nil || st.Branch != w.ID || st.PullRequest == nil || st.PullRequest.Title != w.ID {
			t.Errorf("%s: %+v", w.ID, st)
		}
	}
}

// At most checkoutReads roots are read at once, and the ones still waiting give up when the daemon stops.
func TestWatcherReadsStopWithTheDaemon(t *testing.T) {
	w, err := newWorkspaceWatcher(git.NewService(), func(string, protocol.CheckoutStatus) { t.Error("reported after the watcher was closed") })
	if err != nil {
		t.Fatal(err)
	}
	for range checkoutReads {
		w.reads <- struct{}{}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.refresh(t.TempDir())
	}()
	select {
	case <-done:
		t.Fatal("a read did not wait for its turn")
	case <-time.After(100 * time.Millisecond):
	}
	w.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a waiting read outlived the watcher")
	}
}

// A status read that git could not finish says less than there is, so the last report and what a list already carries both stand.
func TestUnfinishedStatusIsNotReported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the slow git is a shell script")
	}
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	slow := filepath.Join(bin, "slow")
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in *"status --porcelain"*) [ -e "%s" ] && exec sleep 30 ;; esac
exec "%s" "$@"
`, slow, real)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	var reports []protocol.CheckoutStatus
	w, err := newWorkspaceWatcher(git.NewService(), func(_ string, st protocol.CheckoutStatus) { reports = append(reports, st) })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.refresh(repo)
	if len(reports) != 1 || !reports[0].Dirty {
		t.Fatalf("the first read reported %+v", reports)
	}

	if err := os.WriteFile(slow, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.readTimeout = 2 * time.Second
	w.entries[repo] = true
	w.refresh(repo)
	if len(reports) != 1 {
		t.Fatalf("a read that was cut off reported %+v", reports[1])
	}
	list := []protocol.Workspace{{ID: "w", Cwd: repo, CheckoutStatus: &reports[0]}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	(&Daemon{git: git.NewService()}).readCheckouts(ctx, list)
	if !list[0].CheckoutStatus.Dirty {
		t.Fatalf("a list read that was cut off says %+v", *list[0].CheckoutStatus)
	}

	// The file that came meanwhile is still reported once git answers, though the status is the same.
	if err := os.Remove(slow); err != nil {
		t.Fatal(err)
	}
	w.readTimeout = watchReadTimeout
	w.refresh(repo)
	if len(reports) != 2 || !reports[1].Dirty {
		t.Fatalf("after git answered again: %+v", reports)
	}
}

// A workspace based on another branch than the default one is compared with its own base, also when a change on disk is what made the daemon read it.
func TestWatcherReadsAgainstTheBaseOfTheWorkspace(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "start"}, {"branch", "develop"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	w, err := newWorkspaceWatcher(git.NewService(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if st, err := w.read(repo); err != nil || st.BaseBranch != "main" {
		t.Fatalf("without a workspace: %q, %v", st.BaseBranch, err)
	}
	w.SetBaseOf(func(string) string { return "develop" })
	if st, err := w.read(repo); err != nil || st.BaseBranch != "develop" {
		t.Fatalf("of a workspace on develop: %q, %v", st.BaseBranch, err)
	}
}
