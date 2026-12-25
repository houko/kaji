//go:build !js && !ios && !android

package workspace

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestChangesCheckout(t *testing.T) {
	for args, want := range map[string]string{
		"-C /r --no-optional-locks rebase --interactive HEAD~2": "/r",
		"rebase --continue":                 "/dir",
		"reset --hard HEAD~1":               "/dir",
		"--literal-pathspecs restore a.txt": "/dir",
		"restore --staged a.txt":            "",
		"restore --staged --worktree a.txt": "/dir",
		"apply --cached":                    "",
		"apply --reverse":                   "/dir",
		"commit --file -":                   "",
		"commit --amend --file -":           "/dir",
		"stash push":                        "/dir",
		"stash list":                        "",
		"stash drop stash@{0}":              "",
		"bisect start":                      "/dir",
		"worktree remove /other":            "/other",
		"worktree add /new":                 "",
		"rm --cached a.txt":                 "",
		"log --all":                         "",
		"status":                            "",
		"":                                  "",
	} {
		dir, changes := changesCheckout(host.Command{Name: "git", Args: strings.Fields(args), Dir: "/dir"})
		if changes != (want != "") || changes && dir != want {
			t.Errorf("git %s: %q, %v; want %q", args, dir, changes, want)
		}
	}
	if _, changes := changesCheckout(host.Command{Name: "/opt/homebrew/bin/git", Args: []string{"reset"}}); !changes {
		t.Error("git by its path is not recognised")
	}
	if _, changes := changesCheckout(host.Command{Name: "gh", Args: []string{"pr", "list"}}); changes {
		t.Error("gh changes nothing in the checkout")
	}
}

// TestQuestionTakesNoTime answers the session question long after the time the view gives a command.
func TestQuestionTakesNoTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &daemonHost{hold: func(ctx context.Context, _ string) (bool, error) {
			time.Sleep(10 * time.Minute)
			return true, ctx.Err()
		}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		a, done := newAllowance(ctx)
		defer done()
		time.Sleep(10 * time.Second)
		if waited, err := h.ask(a, ""); !waited || err != nil {
			t.Fatalf("the question = %v, %v", waited, err)
		}
		time.Sleep(49 * time.Second)
		if a.Err() != nil {
			t.Fatalf("the command lost time to the question: %v", context.Cause(a))
		}
		time.Sleep(2 * time.Second)
		if err := a.failure(errors.New("stopped")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("after its own time the command ended with %v", err)
		}
	})
}

func TestAllowanceEndsWhenCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		a, done := newAllowance(ctx)
		defer done()
		a.pause()
		cancel()
		synctest.Wait()
		if err := a.failure(errors.New("stopped")); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled during the question: %v", err)
		}
		a.resume()
		late, doneLate := newAllowance(ctx)
		defer doneLate()
		if late.Err() == nil {
			t.Fatal("a command may still start after the user cancelled")
		}
	})
}

// TestStashLeftByLostConnection names the stash once the connection stayed away in the middle of a checkout.
func TestStashLeftByLostConnection(t *testing.T) {
	h := &daemonHost{}
	h.setLanguage("en")
	git := func(args string) host.Command { return host.Command{Name: "git", Args: strings.Fields(args)} }
	gone := errors.New("not connected")
	begin := func() { h.write = repositoryWrite{running: true} }
	begin()
	if err := h.afterRun(git("stash push --quiet"), 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.afterRun(git("switch other"), 1, nil); err != nil {
		t.Fatalf("a refused switch: %v", err)
	}
	h.write.lost = true
	if err := h.afterRun(git("stash pop --quiet --index"), -1, gone); err == nil || !strings.Contains(err.Error(), "newest stash") {
		t.Fatalf("the stash is not named: %v", err)
	}
	begin()
	h.write.lost = true
	if err := h.afterRun(git("switch other"), -1, gone); !errors.Is(err, gone) {
		t.Fatalf("a stash is named that nobody made: %v", err)
	}
	begin()
	_ = h.afterRun(git("stash push --quiet"), 0, nil)
	_ = h.afterRun(git("stash pop --quiet --index"), 0, nil)
	h.write.lost = true
	if err := h.afterRun(git("submodule update"), -1, gone); !errors.Is(err, gone) {
		t.Fatalf("a stash is named that was taken back: %v", err)
	}
}

func TestWorkspacePath(t *testing.T) {
	folder := &openRepository{workspace: protocol.Workspace{Cwd: "/link/app/apps/web"}, host: &daemonHost{os: "darwin"}, top: "/repo/app", prefix: "apps/web/"}
	windows := &openRepository{workspace: protocol.Workspace{Cwd: `C:\src\app`}, host: &daemonHost{os: "windows"}, top: "C:/src/app"}
	for _, c := range []struct {
		r                       *openRepository
		path, rel               string
		inWorkspace, inCheckout bool
	}{
		{folder, "/repo/app/apps/web/README.md", "README.md", true, true},
		{folder, "/link/app/apps/web/src/a.ts", "src/a.ts", true, true},
		{folder, "/repo/app/apps/web", "", true, true},
		{folder, "/repo/app/README.md", "README.md", false, true},
		{folder, "/repo/app/apps/web2/a.ts", "apps/web2/a.ts", false, true},
		{folder, "/tmp/copy/README.md", "", false, false},
		{windows, `C:\src\app\cmd\main.go`, "cmd/main.go", true, true},
	} {
		rel, inWorkspace, inCheckout := c.r.workspacePath(c.path)
		if inWorkspace != c.inWorkspace || inCheckout != c.inCheckout || inWorkspace && rel != c.rel {
			t.Errorf("%s: %q, %v, %v", c.path, rel, inWorkspace, inCheckout)
		}
	}
	if got := folder.namedTop(); got != "/link/app" {
		t.Errorf("the checkout as the workspace names it = %q", got)
	}
	if got := windows.namedTop(); got != "C:/src/app" {
		t.Errorf("the checkout as the workspace names it = %q", got)
	}
}
