//go:build !js && !ios && !android

package workspace

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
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
