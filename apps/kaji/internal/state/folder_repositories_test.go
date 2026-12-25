package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func repositoryPaths(s *AppState) (out []string) {
	for _, r := range s.FolderRepositories.GetUntracked().Repositories {
		out = append(out, r.Path+" "+r.Status.Branch)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFolderRepositoriesShow(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.Workspaces.Set(append(s.Workspaces.GetUntracked(), protocol.Workspace{ID: "folder", Cwd: "/folder"}))
	s.SelectWorkspace("folder")
	app.WaitUntil(5*time.Second, func() bool {
		return equalStrings(repositoryPaths(s), []string{"api main", "web next"})
	})
	if !s.HoldsRepositories() {
		t.Fatal("the folder does not count as one that holds repositories")
	}

	// A status the daemon pushes for one of them reaches its row, and one of another folder none.
	now := time.Now()
	s.noteFolderRepository("/folder/web/", protocol.CheckoutStatus{Cwd: "/folder/web", IsGitRepo: true, Branch: "pushed", UpdatedAt: now})
	s.noteFolderRepository("/folder/web", protocol.CheckoutStatus{Cwd: "/folder/web", IsGitRepo: true, Branch: "older", UpdatedAt: now.Add(-time.Minute)})
	s.noteFolderRepository("/elsewhere/web", protocol.CheckoutStatus{Cwd: "/elsewhere/web", IsGitRepo: true, Branch: "other"})
	if got := repositoryPaths(s); !equalStrings(got, []string{"api main", "web pushed"}) {
		t.Fatalf("after the pushed statuses: %v", got)
	}

	// A list that could not be read leaves the last one.
	d.fail("busy", protocol.MsgFolderRepositoriesReq)
	asked := d.times(protocol.MsgFolderRepositoriesReq)
	s.RefreshWorkspaceSurface("folder", "/folder", "")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgFolderRepositoriesReq) == asked+1 })
	settleAnswers(app)
	if got := len(repositoryPaths(s)); got != 2 {
		t.Fatalf("%d repositories after a failed refresh", got)
	}

	// The next workspace, an ordinary one, does not have them, not even while it is being read.
	release := d.hold(surfaceReads...)
	s.SelectWorkspace("a")
	app.Settle()
	if got := repositoryPaths(s); len(got) != 0 || s.HoldsRepositories() {
		t.Fatalf("the workspace after it shows %v", got)
	}
	release()
	waitSurface(t, app, s, surfaceOf("a"))
}

// An ordinary workspace is read as before: it does not even ask for repositories below it.
func TestOrdinaryWorkspaceAsksForNoRepositories(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	settleAnswers(app)
	if n := d.times(protocol.MsgFolderRepositoriesReq); n != 0 || s.HoldsRepositories() {
		t.Fatalf("asked %d times", n)
	}
}

// A daemon from before the request refuses it, and the folder shows as it always did, without a word about it.
func TestOlderDaemonLeavesTheFolderAsItWas(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.fail("unsupported RPC: "+protocol.MsgFolderRepositoriesReq, protocol.MsgFolderRepositoriesReq)
	s.Workspaces.Set(append(s.Workspaces.GetUntracked(), protocol.Workspace{ID: "folder", Cwd: "/folder"}))
	s.SelectWorkspace("folder")
	app.WaitUntil(5*time.Second, func() bool { return s.CheckoutStatus.GetUntracked() != nil })
	settleAnswers(app)
	if st := s.CheckoutStatus.GetUntracked(); st.IsGitRepo || st.Cwd != "/folder" || s.HoldsRepositories() || len(repositoryPaths(s)) != 0 {
		t.Fatalf("status %+v, repositories %v", st, repositoryPaths(s))
	}
	if app.Exists("text:/unsupported/") {
		t.Fatal("the refusal is shown")
	}
}
