//go:build !js && !ios && !android

package workspace

import (
	"strings"
	"testing"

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
