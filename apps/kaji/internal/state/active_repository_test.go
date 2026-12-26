package state

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startInFolder opens the workspace on /folder and waits for its list.
func startInFolder(t *testing.T) (*nsgotest.App, *AppState, *surfaceDaemon) {
	t.Helper()
	app, s, d := startSurfaceApp(t)
	s.Workspaces.Set(append(s.Workspaces.GetUntracked(), protocol.Workspace{ID: "folder", Cwd: "/folder", ProjectID: "shop"}))
	s.SelectWorkspace("folder")
	app.WaitUntil(5*time.Second, func() bool { return len(repositoryPaths(s)) == 2 })
	settleAnswers(app)
	return app, s, d
}

func shownCheckout(s *AppState) string {
	if st := s.CheckoutStatus.GetUntracked(); st != nil {
		return st.Cwd
	}
	return ""
}

func choose(app *nsgotest.App, s *AppState, repository string) {
	s.ChooseRepository(repository)
	app.WaitUntil(5*time.Second, func() bool { return shownCheckout(s) == repositoryDir("/folder", repository) })
	settleAnswers(app)
}

func TestChooseRepository(t *testing.T) {
	app, s, d := startInFolder(t)
	choose(app, s, "api")
	for _, kind := range []string{protocol.MsgCheckoutStatusReq, protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutCommitsReq, protocol.MsgCheckoutBranchesReq} {
		if got := d.lastCwd(kind); got != "/folder/api" {
			t.Errorf("%s asked about %q", kind, got)
		}
	}
	if got := d.lastCwd(protocol.MsgFileListReq); got != "/folder" {
		t.Errorf("the files are those of %q", got)
	}
	ws := s.GitWorkspace()
	if ws.ID != "folder" || ws.Cwd != "/folder/api" || ws.ProjectID != "" || s.SelectedWorkspace().Cwd != "/folder" || s.HoldsRepositories() {
		t.Fatalf("git works in %+v", ws)
	}
	if got := s.chosenRepositories.GetUntracked()["folder"].Path; got != "api" {
		t.Fatalf("remembered as %q, not relative to the workspace", got)
	}
	if got := s.WorkspacePath("cmd/main.go"); got != "api/cmd/main.go" {
		t.Errorf("a file of its diff opens as %q", got)
	}
	if got := s.CheckoutPath("cmd/main.go"); got != "cmd/main.go" {
		t.Errorf("git gets a file of its diff as %q", got)
	}
	// Text about the pull request names the repository. A quote from the browser's console, which is attached the same way, is not about one.
	s.AttachPRContext("Console", "browser-console:1", "TypeError")
	if got := s.PendingAttachments.GetUntracked(); len(got) != 1 || got[0].Data != "TypeError" {
		t.Errorf("the quote is attached as %+v", got)
	}

	// The choice is still there after another workspace was open, and the list is one step away.
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	s.SelectWorkspace("folder")
	app.WaitUntil(5*time.Second, func() bool { return shownCheckout(s) == "/folder/api" && len(repositoryPaths(s)) == 2 })
	s.ChooseRepository("")
	if !s.HoldsRepositories() {
		t.Error("the list does not show at once")
	}
	settleAnswers(app)
	if !s.HoldsRepositories() || s.GitWorkspace().Cwd != "/folder" {
		t.Errorf("back at the list, git works in %q", s.GitWorkspace().Cwd)
	}
}

// What was asked about one repository must not show under the next.
func TestLateAnswersOfTheOtherRepository(t *testing.T) {
	app, s, d := startInFolder(t)
	release := d.hold(protocol.MsgCheckoutStatusReq, protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutCommitsReq, protocol.MsgCheckoutBranchesReq)
	s.ChooseRepository("api")
	app.WaitUntil(5*time.Second, func() bool {
		return d.lastCwd(protocol.MsgCheckoutBranchesReq) == "/folder/api" && d.lastCwd(protocol.MsgCheckoutStatusReq) == "/folder/api"
	})
	// From here on the daemon answers at once, so the answers about web come before those about api.
	d.mu.Lock()
	clear(d.held)
	d.mu.Unlock()
	choose(app, s, "web")
	release()
	settleAnswers(app)
	if got := shownCheckout(s); got != "/folder/web" {
		t.Errorf("the status of %q shows", got)
	}
	if got := s.DiffFiles.GetUntracked(); len(got) != 1 || got[0].Path != "folder/web.txt" {
		t.Errorf("the changes of %v show", got)
	}
	if got := s.GitCommits.GetUntracked(); len(got) != 1 || got[0].Hash != "folder/web" {
		t.Errorf("the commits of %v show", got)
	}
	if got := s.GitBranches.GetUntracked(); len(got) != 1 || got[0] != "branch-folder/web" {
		t.Errorf("the branches of %v show", got)
	}
}

// Work keeps the checkout it was started in, and its progress and its failure stay with that one.
func TestWorkStaysInItsRepository(t *testing.T) {
	app, s, _ := startInFolder(t)
	choose(app, s, "api")
	asked := *s.GitWorkspace()
	s.Ship.CommitOpen.Set(true)
	app.Settle()
	choose(app, s, "web")
	if s.Ship.CommitOpen.GetUntracked() {
		t.Error("the commit dialog of api is open over web")
	}
	at, end := make(chan string, 1), make(chan struct{})
	s.Ship.RunIn(asked, ShipPush, time.Minute, func(_ context.Context, _ *client.Client, ws protocol.Workspace, _ func(ShipStage)) (ShipResult, error) {
		at <- ws.Cwd
		<-end
		return ShipResult{Stage: ShipStagePush}, &protocol.CheckoutError{Code: protocol.CheckoutErrPushRejected, Message: "rejected"}
	})
	if got := <-at; got != "/folder/api" {
		t.Fatalf("pushed in %q", got)
	}
	if s.Ship.Running() || s.GitRecovery.Busy() {
		t.Error("web shows the push of api")
	}
	close(end)
	settleAnswers(app)
	if got := shownCheckout(s); got != "/folder/web" {
		t.Errorf("the end of the push shows the status of %q", got)
	}
	if s.Ship.Current().Phase != ShipIdle || s.GitRecovery.Active() != nil {
		t.Error("web shows the failure of api")
	}
	choose(app, s, "api")
	if f := s.GitRecovery.Active(); s.Ship.Current().Phase != ShipFailed || f == nil || f.Cwd != "/folder/api" {
		t.Errorf("api shows run %+v and failure %+v", s.Ship.Current(), f)
	}

	// Its end finds the list when the user went back there.
	done := make(chan struct{})
	s.Ship.Dismiss()
	s.Ship.Run(ShipPull, time.Minute, func(context.Context, *client.Client, protocol.Workspace, func(ShipStage)) (ShipResult, error) {
		<-done
		return ShipResult{Stage: ShipStagePull}, errors.New("no upstream")
	})
	s.ChooseRepository("")
	close(done)
	settleAnswers(app)
	if !s.HoldsRepositories() || shownCheckout(s) != "/folder" {
		t.Errorf("the list gave way to %q", shownCheckout(s))
	}
}

// A repository that was deleted or moved gives way to the list, which says so. The folder's own git, which may be a repository further up, never takes its place.
func TestRepositoryGone(t *testing.T) {
	app, s, d := startInFolder(t)
	choose(app, s, "api")
	d.lose("/folder/api")
	s.RefreshWorkspaceSurface("folder", "/folder", "")
	app.WaitUntil(5*time.Second, func() bool { return s.ActiveRepository() == "" })
	app.WaitFor("text:/no longer has the repository api/", 5*time.Second)
	settleAnswers(app)
	if got := repositoryPaths(s); !equalStrings(got, []string{"web next"}) || !s.HoldsRepositories() {
		t.Fatalf("the list shows %v", got)
	}
	if _, ok := s.chosenRepositories.GetUntracked()["folder"]; ok {
		t.Error("it is still remembered")
	}
}

// A read that failed says nothing about the repository.
func TestRepositoryStaysWhenItCannotBeRead(t *testing.T) {
	app, s, d := startInFolder(t)
	choose(app, s, "api")
	d.fail("the disk is busy", protocol.MsgCheckoutStatusReq)
	s.RefreshWorkspaceSurface("folder", "/folder", "")
	settleAnswers(app)
	if s.ActiveRepository() != "api" || shownCheckout(s) != "/folder/api" {
		t.Fatalf("%q is chosen and %q shows", s.ActiveRepository(), shownCheckout(s))
	}
}

func TestIsRepositoryRoot(t *testing.T) {
	for _, c := range []struct {
		st   protocol.CheckoutStatus
		want bool
	}{
		{protocol.CheckoutStatus{IsGitRepo: true}, true},
		{protocol.CheckoutStatus{}, false},
		{protocol.CheckoutStatus{IsGitRepo: true, Dir: "shop/api"}, false}, // a plain folder in a repository further up
	} {
		if got := isRepositoryRoot(c.st); got != c.want {
			t.Errorf("%+v: %v", c.st, got)
		}
	}
}

// The host and the sessions know a note by its place in the workspace, and the diff of the repository by its place there.
func TestReviewNotesOfARepository(t *testing.T) {
	app, s, _ := startInFolder(t)
	s.ReviewNotes.apply(protocol.ReviewNotesUpdate{WorkspaceID: "folder", Notes: []protocol.ReviewNote{{ID: "1", File: "api/main.go"}, {ID: "2", File: "web/index.ts"}, {ID: "3", File: "api-old/main.go"}}})
	choose(app, s, "api")
	got := s.ReviewNotes.Selected()
	if len(got) != 1 || got[0].ID != "1" || got[0].File != "main.go" {
		t.Fatalf("api has %+v", got)
	}
	if n := s.ReviewNotes.stored(got[0]); n.File != "api/main.go" {
		t.Errorf("stored under %q", n.File)
	}
	if c := s.ReviewNotes.forSession(ReviewComment{Thread: &protocol.PRThread{Path: "main.go", Line: 3}}); c.Location() != "api/main.go:3" {
		t.Errorf("a session hears of %q", c.Location())
	}
	s.ReviewNotes.SetDraft(protocol.ReviewNote{File: "main.go", Body: "why?"})
	choose(app, s, "web")
	if _, ok := s.ReviewNotes.Draft(); ok {
		t.Error("the comment begun in api is open in web")
	}
	if got := s.ReviewNotes.Selected(); len(got) != 1 || got[0].ID != "2" {
		t.Errorf("web has %+v", got)
	}
}

// An ordinary workspace works as it did before there was a repository to choose.
func TestOrdinaryWorkspaceHasNoActiveRepository(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	list := s.Workspaces.GetUntracked()
	list[0].ProjectID, list[0].Branch, list[0].BaseBranch, list[0].OriginalWorkDir = "shop", "fix", "main", "/origin"
	s.Workspaces.Set(append([]protocol.Workspace(nil), list...))
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	if got, want := s.GitWorkspace(), s.SelectedWorkspace(); !reflect.DeepEqual(got, want) {
		t.Errorf("git works in %+v, not %+v", got, want)
	}
	if s.ActiveRepository() != "" || s.CheckoutID() != "a" || s.checkoutIDOf(*s.SelectedWorkspace()) != "a" {
		t.Errorf("repository %q, checkout %q", s.ActiveRepository(), s.CheckoutID())
	}
	if got := s.InRepository("Fix it"); got != "Fix it" {
		t.Errorf("the prompt became %q", got)
	}
	for _, file := range []string{"cmd/main.go", "../other.go", ""} {
		if got := s.WorkspacePath(file); got != file {
			t.Errorf("%q opens as %q", file, got)
		}
	}
	for _, kind := range surfaceReads {
		if got := d.lastCwd(kind); got != "/a" {
			t.Errorf("%s asked about %q", kind, got)
		}
	}
}

func TestCheckoutIDOf(t *testing.T) {
	_, s, _ := startSurfaceApp(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "unix", Cwd: "/work/shop"}, {ID: "windows", Cwd: `C:\work\shop`}})
	for _, c := range []struct{ id, cwd, want string }{
		{"unix", "/work/shop", "unix"},
		{"unix", "/work/shop/", "unix"},
		{"unix", repositoryDir("/work/shop", "tools/deploy"), "unix/tools/deploy"},
		{"unix", "/elsewhere", "unix"},
		{"windows", repositoryDir(`C:\work\shop`, "tools/deploy"), "windows/tools/deploy"},
		{"closed", "/work/shop", "closed"},
	} {
		if got := s.checkoutIDOf(protocol.Workspace{ID: c.id, Cwd: c.cwd}); got != c.want {
			t.Errorf("%s in %s is %q, want %q", c.id, c.cwd, got, c.want)
		}
	}
}

// Every git request of the app takes its folder from GitWorkspace. One that took it from SelectedWorkspace would silently keep to the parent folder while a repository is chosen.
func TestGitRequestsUseGitWorkspace(t *testing.T) {
	// These read both on purpose.
	allowed := map[string]string{
		"refreshWorkspaceSurface": "it reads the files of the workspace and git in the chosen repository",
		"newTurnFiles":            "a turn's checkpoints are taken in the session's folder",
	}
	fset := token.NewFileSet()
	parse := func(dir string, visit func(name string, fn *ast.FuncDecl)) {
		t.Helper()
		err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
					visit(path+": "+fn.Name.Name, fn)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	about := regexp.MustCompile(`^Msg(Checkout|Forge|PullRequest|FolderRepositories)`)
	requests := map[string]bool{"DownloadFileVersion": true}
	parse("../../../../packages/client", func(_ string, fn *ast.FuncDecl) {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && about.MatchString(sel.Sel.Name) {
				requests[fn.Name.Name] = true
			}
			return true
		})
	})
	if !requests["CheckoutStatus"] || !requests["Push"] || !requests["SubmitPRReview"] {
		t.Fatalf("the client's git requests were not found: %v", requests)
	}
	used := map[string]bool{}
	check := func(name string, fn *ast.FuncDecl) {
		takesFolder, request := false, ""
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				takesFolder = takesFolder || n.Sel.Name == "SelectedWorkspace"
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || len(n.Args) < 2 || !requests[sel.Sel.Name] {
					return true
				}
				if ctx, ok := n.Args[0].(*ast.Ident); ok && ctx.Name == "ctx" {
					request = sel.Sel.Name
				}
			}
			return true
		})
		if !takesFolder || request == "" {
			return
		}
		if allowed[fn.Name.Name] != "" {
			used[fn.Name.Name] = true
			return
		}
		t.Errorf("%s asks git (%s) and uses SelectedWorkspace; use GitWorkspace", name, request)
	}
	parse(".", check)
	parse("../ui", check)
	for name := range allowed {
		if !used[name] {
			t.Errorf("%s needs no exception any more", name)
		}
	}
}

// A repository in a further folder goes by its full path, also when the folder's name begins with the workspace's.
func TestRepositoryOfAFurtherFolder(t *testing.T) {
	app, s, d := startInFolder(t)
	list := append([]protocol.Workspace(nil), s.Workspaces.GetUntracked()...)
	for i := range list {
		if list[i].ID == "folder" {
			list[i].ExtraDirs = []string{"/folder-money", "/libs"}
		}
	}
	s.Workspaces.Set(list)
	choose(app, s, "/folder-money")
	ws := s.GitWorkspace()
	if ws.Cwd != "/folder-money" || d.lastCwd(protocol.MsgCheckoutDiffReq) != "/folder-money" || d.lastCwd(protocol.MsgFileListReq) != "/folder" {
		t.Fatalf("git works in %q", ws.Cwd)
	}
	if !s.InCheckout(*ws) || s.checkoutIDOf(*ws) != s.CheckoutID() {
		t.Errorf("the checkout is %q, its work %q", s.CheckoutID(), s.checkoutIDOf(*ws))
	}
	if got := s.WorkspacePath("round.go"); got != "/folder-money/round.go" {
		t.Errorf("a file of its diff opens as %q", got)
	}
	for repository, want := range map[string]string{"": "folder", "api": "api", "/folder-money": "folder-money", "/libs/colors": "libs/colors"} {
		if got := s.RepositoryName(repository); got != want {
			t.Errorf("%q is called %q, not %q", repository, got, want)
		}
	}
	s.ReviewNotes.apply(protocol.ReviewNotesUpdate{WorkspaceID: "folder", Notes: []protocol.ReviewNote{{ID: "1", File: "/folder-money/round.go"}, {ID: "2", File: "api/main.go"}}})
	if got := s.ReviewNotes.Selected(); len(got) != 1 || got[0].File != "round.go" {
		t.Errorf("it has the notes %+v", got)
	}
	s.ChooseRepository("")
	if got := s.ReviewNotes.Selected(); len(got) != 1 || got[0].ID != "2" {
		t.Errorf("the workspace has the notes %+v", got)
	}
	if got := repositoryDir(`C:\work\shop`, "C:/libs/colors"); got != `C:\libs\colors` {
		t.Errorf("on Windows it is at %q", got)
	}
}
