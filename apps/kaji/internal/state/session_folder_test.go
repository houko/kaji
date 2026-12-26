package state

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionFolderIsAnotherWorktreeUntilItsNoticeIsClosed(t *testing.T) {
	s := newSessionSplitTestState(t)
	s.closedFolderNotices = core.NewSignalFunc(s.Scope, map[string]string(nil), nil)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", ProjectID: "p", Cwd: "/work/app"}, {ID: "ws-2", Cwd: "/trees/docs"}, {ID: "ws-3", Cwd: "/trees/parser", Archived: true}})
	works := func(dir string) {
		s.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
			next := append([]protocol.SessionSnapshot(nil), all...)
			next[0].WorkFolder = dir
			return next
		})
	}
	for _, c := range []struct{ name, dir, workspace, shown string }{
		{"its own folder", "", "", ""},
		{"a worktree without a workspace", "/trees/lexer", "", "/trees/lexer"},
		{"a worktree of an archived workspace", "/trees/parser", "", "/trees/parser"},
		{"a worktree with a workspace", "/trees/docs", "ws-2", "/trees/docs"},
		{"its own workspace", "/work/app", "", ""},
	} {
		works(c.dir)
		if got := s.SelectedSessionFolder(); got.Dir != c.shown || got.WorkspaceID != c.workspace {
			t.Errorf("%s: %+v", c.name, got)
		}
	}

	works("/trees/lexer")
	s.CloseFolderNotice(s.SelectedSessionFolder())
	if got := s.SelectedSessionFolder(); got.Dir != "" {
		t.Errorf("a closed notice still shows %+v", got)
	}
	works("/trees/docs")
	if got := s.SelectedSessionFolder(); got.Dir != "/trees/docs" {
		t.Errorf("after another move the notice is %+v", got)
	}
}

func TestSameWorktree(t *testing.T) {
	real, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := os.Mkdir(filepath.Join(real, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	real, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		resolved, dir string
		same          bool
	}{
		{filepath.Join(real, "docs"), filepath.Join(link, "docs"), true},
		{`C:\trees\docs`, "C:/trees/docs/", true},
		{"/trees/docs", "/other/docs", false},
		{"/trees/docs", "/trees/docs2", false},
	} {
		if got := sameWorktree(c.resolved, c.dir); got != c.same {
			t.Errorf("%s and %s: %v", c.resolved, c.dir, got)
		}
	}
}
