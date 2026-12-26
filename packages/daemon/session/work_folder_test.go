//go:build !js

package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkedInIsWhereACallChangesFiles(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	failed := 1
	edit := func(path string) *protocol.ToolCallDetail {
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: path}
	}
	for name, c := range map[string]struct {
		detail *protocol.ToolCallDetail
		want   string
	}{
		"an edit":                     {edit("/work/fix/main.go"), "/work/fix"},
		"an edit of its own":          {edit("api/main.go"), "/repo/api"},
		"a read":                      {&protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "/work/fix/main.go"}, ""},
		"a commit after cd":           {shell("cd /work/fix && git add -A && git commit -m \"$(cat /tmp/m)\""), "/work/fix"},
		"a commit with -C":            {shell("git -C ../fix -c user.name=x commit -m 'a b'"), "/fix"},
		"a commit in the home folder": {shell("cd ~/fix; git commit -am x"), filepath.Join(home, "fix")},
		"a commit after a subshell":   {shell("(cd /work/fix && git status) && git commit -am x"), "/repo"},
		"two commits":                 {shell("(cd /work/a && git commit -am x); (cd /work/b && git commit -am x)"), "/work/b"},
		"a look":                      {shell("cd /work/fix && git status && git -C /work/other log"), ""},
		"a new worktree":              {shell("git worktree add -b fix ../fix"), ""},
		"a folder only the run knows": {shell("cd \"$DIR\" && git commit -am x"), ""},
		"a commit that failed":        {&protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "git -C /work/fix commit", ExitCode: &failed}, ""},
		"a command run elsewhere":     {&protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "git commit -am x", Cwd: "/work/fix"}, "/work/fix"},
		"no script":                   {shell("cd 'open"), ""},
	} {
		if got := workedIn(c.detail, "/repo"); filepath.ToSlash(got) != filepath.ToSlash(c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestSessionFollowsTheWorktreeItWorksIn(t *testing.T) {
	mgr := newOpsTestManager(t)
	main := t.TempDir()
	inside, outside := filepath.Join(main, ".worktrees", "fix"), filepath.Join(t.TempDir(), "other")
	for _, dir := range []string{inside, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mgr.SetWorktreeLister(func(context.Context, string) ([]protocol.WorktreeEntry, error) {
		return []protocol.WorktreeEntry{{Path: main, Main: true}, {Path: inside}, {Path: outside}}, nil
	})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: main, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	_, sink, end, ok := mgr.startAutonomousTurn(ag.ID, "turn-1")
	if !ok {
		t.Fatal("the turn did not start")
	}
	pushed := make(chan string, 20)
	last := ""
	t.Cleanup(mgr.Subscribe("folder-test", Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		if a.WorkFolder != last {
			last = a.WorkFolder
			pushed <- last
		}
	}}))
	call := func(id string, d *protocol.ToolCallDetail) {
		sink.OnToolCallStart(id, "tool", d)
		sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, nil)
	}
	want := func(folder string) {
		t.Helper()
		select {
		case got := <-pushed:
			if got != folder {
				t.Fatalf("the clients were told %q, want %q", got, folder)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("the clients were not told %q", folder)
		}
	}
	edit := func(dir string) *protocol.ToolCallDetail {
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: filepath.Join(dir, "main.go")}
	}
	call("1", edit(inside))
	want(inside)
	if saved, _, err := mgr.store.GetSession(ag.ID); err != nil || saved.WorkFolder != inside {
		t.Fatalf("stored %q, %v", saved.WorkFolder, err)
	}
	// A plan in a temporary folder says nothing about the checkout.
	call("2", edit(t.TempDir()))
	call("3", edit(outside))
	want(outside)
	call("4", edit(main))
	want("")
	call("5", edit(outside))
	want(outside)
	if err := os.RemoveAll(outside); err != nil {
		t.Fatal(err)
	}
	call("6", shell("git worktree remove "+outside))
	want("")
	end(providers.TurnResult{}, nil)
}
