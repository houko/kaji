//go:build !js

package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shopFolder makes a plain folder that holds three repositories: web, a clone two commits ahead of its origin and one behind, api on a branch with three changed files, and tools/deploy without a change.
func shopFolder(t *testing.T) string {
	t.Helper()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	folder, err := os.MkdirTemp("/tmp", "shop-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save := func(dir, name, text string) {
		t.Helper()
		write(dir, name, text)
		fixture.RunGitT(t, dir, "add", "-A")
		fixture.RunGitT(t, dir, "commit", "-m", "Change "+name)
	}
	repo := func(dir string) {
		t.Helper()
		write(dir, "README.md", "# "+filepath.Base(dir)+"\n")
		fixture.RunGitT(t, dir, "init", "-b", "main")
		save(dir, "main.go", "package main\n\nfunc main() {}\n")
	}
	origin := filepath.Join(t.TempDir(), "web")
	repo(origin)
	web := filepath.Join(folder, "web")
	fixture.RunGitT(t, folder, "clone", origin, web)
	save(web, "cart.go", "package main\n")
	save(web, "prices.go", "package main\n")
	save(origin, "menu.go", "package main\n")
	fixture.RunGitT(t, web, "fetch")
	api := filepath.Join(folder, "api")
	repo(api)
	fixture.RunGitT(t, api, "checkout", "-b", "fix/order-totals")
	write(api, "main.go", "package main\n\nfunc main() { serve() }\n")
	write(api, "orders.go", "package main\n")
	write(api, "totals.go", "package main\n")
	repo(filepath.Join(folder, "tools", "deploy"))
	return folder
}

// FolderRepositories opens a workspace on a plain folder with repositories below it, on the desktop and on a phone, and an ordinary one beside it.
func FolderRepositories(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	folder := shopFolder(t)
	open := func(cwd, title string) string {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			Cwd: cwd, Title: title,
			InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: title},
			InitialPrompt:  "Summarize this workspace",
		})
		if err != nil || res.Session == nil {
			t.Fatalf("create workspace: %v", err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
		return res.Workspace.ID
	}
	shop, web := open(folder, "Round the totals"), open(filepath.Join(folder, "web"), "Move the menu")

	app := startOn(t, d, core.Size{Width: 1280, Height: 860}, core.IdiomDesktop)
	app.WaitFor("id:ws-row-"+shop, 20*time.Second)
	app.Press("id:ws-row-" + shop)
	app.WaitFor("id:btn-folder-repositories >> text:3 repositories", 10*time.Second)
	if app.Exists("id:btn-branch-switcher") {
		t.Error("the folder has no branch of its own, but the header shows one")
	}
	if app.Exists("id:ship-primary") {
		t.Error("the folder has nothing to push, but the header offers it")
	}
	app.Press("id:btn-folder-repositories")
	const list = "id:pane-diff >> id:folder-repositories >> id:folder-repository-"
	app.WaitFor(list+"web >> text:Working tree clean · ↑2 · ↓1", 5*time.Second)
	app.WaitFor(list+"web >> text:main", 3*time.Second)
	app.WaitFor(list+"api >> text:3 changed files", 3*time.Second)
	app.WaitFor(list+"api >> text:fix/order-totals", 3*time.Second)
	app.WaitFor(list+"tools/deploy >> text:Working tree clean", 3*time.Second)
	app.WaitFor(`id:folder-repositories >> label:"web, main, Working tree clean, 2 commits to push, 1 commit to pull"`, 3*time.Second)
	app.Settle()
	app.Screenshot("folder-repositories/desktop")

	if err := os.WriteFile(filepath.Join(folder, "tools", "deploy", "rollback.sh"), []byte("exit 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Press("id:folder-repositories-refresh")
	app.WaitFor(list+"tools/deploy >> text:1 changed file", 10*time.Second)
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git >> id:folder-repositories", 5*time.Second)

	// A workspace on one of the repositories is an ordinary one.
	app.Press("id:ws-row-" + web)
	app.WaitFor("id:btn-branch-switcher >> text:main", 10*time.Second)
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git >> id:git-commit-graph >> text:Change prices.go", 10*time.Second)
	if app.Exists("id:folder-repositories") || app.Exists("id:btn-folder-repositories") {
		t.Error("an ordinary workspace lists repositories")
	}

	phone := startOn(t, d, core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	phone.WaitFor("id:tab-bar", 8*time.Second)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, shop)
	phone.Press("id:ws-row-" + shop)
	phone.WaitFor("id:thread-contact", 5*time.Second)
	phone.Press("id:thread-contact")
	phone.WaitFor("id:contact-pane-diff", 5*time.Second)
	phone.ScrollIntoView("id:contact-pane-diff")
	phone.Press("id:contact-pane-diff")
	for path, standing := range map[string]string{"api": "3 changed files", "web": "Working tree clean · ↑2 · ↓1", "tools/deploy": "1 changed file"} {
		phone.WaitFor(fmt.Sprintf("id:folder-repository-%s >> text:%s", path, standing), 10*time.Second)
	}
	phone.Settle()
	phone.Screenshot("folder-repositories/phone")
}

// FolderWorktrees starts a workspace that has a worktree of every repository of a folder from the dialog, and archives it with them.
func FolderWorktrees(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	folder := shopFolder(t)
	t.Cleanup(func() { _ = os.RemoveAll(folder + "-wt-feat-round-totals") })
	if err := os.WriteFile(filepath.Join(folder, "AGENTS.md"), []byte("Run make first.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := startOn(t, d, core.Size{Width: 1280, Height: 860}, core.IdiomDesktop)
	app.WaitFor("id:sidebar-new", 20*time.Second)
	fixture.OpenNewWorkspaceDialog(app)
	app.Type("id:new-ws-path", folder)
	app.Type("id:new-ws-title", "Round the totals")
	app.Press("id:new-ws-worktree-switch")
	app.WaitFor("id:new-ws-branch", 3*time.Second)
	app.Settle()
	app.Type("id:new-ws-branch", "feat/round-totals")
	app.Press("id:new-ws-submit")
	var ws protocol.Workspace
	app.WaitUntil(20*time.Second, func() bool {
		list, err := cl.ListWorkspaces(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if len(w.RepositoryWorktrees) == 3 {
				ws = w
			}
		}
		return ws.ID != ""
	})
	// The dialog lies over the header until it has left.
	app.WaitForGone("id:new-workspace-dialog", 10*time.Second)
	app.WaitFor("id:btn-folder-repositories >> text:3 repositories", 10*time.Second)
	app.Press("id:btn-folder-repositories")
	const list = "id:pane-diff >> id:folder-repositories >> id:folder-repository-"
	for _, repo := range ws.RepositoryWorktrees {
		app.WaitFor(list+repo+" >> text:feat/round-totals", 10*time.Second)
	}
	app.Settle()
	app.Screenshot("folder-worktrees/desktop")

	if err := os.WriteFile(filepath.Join(ws.Cwd, "PLAN.md"), []byte("Round up.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.RightClick("id:ws-row-" + ws.ID)
	app.Press("id:ws-menu-archive-" + ws.ID)
	app.WaitFor("id:archive-confirm-dialog", 10*time.Second)
	app.WaitFor("text:1 local file not in the main checkout: PLAN.md", 3*time.Second)
	app.Settle()
	app.Screenshot("folder-worktrees/archive")
	app.Press("id:archive-confirm-delete")
	app.WaitForGone("id:ws-row-"+ws.ID, 5*time.Second)
	app.WaitUntil(30*time.Second, func() bool {
		_, err := os.Stat(ws.Cwd)
		return os.IsNotExist(err)
	})
	if _, err := os.Stat(filepath.Join(folder, "api", "orders.go")); err != nil {
		t.Fatal(err)
	}
}

// SwitchRepository works with one repository of a plain folder after the other, on the desktop and on a phone: Changes, Git and the header are about the chosen one, a dialog does not outlive the switch, and a commit stays where it was started.
func SwitchRepository(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	folder := shopFolder(t)
	api, web := filepath.Join(folder, "api"), filepath.Join(folder, "web")
	for _, repo := range []string{api, web} {
		fixture.RunGitT(t, repo, "config", "user.name", "Mira Chen")
		fixture.RunGitT(t, repo, "config", "user.email", "mira@example.com")
		fixture.RunGitT(t, repo, "config", "commit.gpgsign", "false")
	}
	if err := os.WriteFile(filepath.Join(web, "menu.txt"), []byte("Tea\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd: folder, Title: "Round the totals",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Round the totals"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || made.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, made.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	shop := made.Workspace.ID
	head := func(repo string) string { return fixture.ShipGitOutput(t, repo, "log", "-1", "--format=%s") }

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, fixture.EnglishStorage(nil), nsgotest.Size(1280, 860), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitFor("id:ws-row-"+shop, 20*time.Second)
	app.Press("id:ws-row-" + shop)
	app.WaitFor("id:btn-folder-repositories", 10*time.Second)
	app.Press("id:btn-folder-repositories")
	app.WaitFor("id:folder-repository-api", 5*time.Second)
	app.Press("id:folder-repository-api")
	app.WaitFor("id:btn-repository-switcher >> text:api", 10*time.Second)
	app.WaitFor("id:btn-branch-switcher >> text:fix/order-totals", 5*time.Second)
	app.WaitFor("id:diff-file-orders.go", 10*time.Second)
	if app.Exists("id:folder-repositories") {
		t.Error("the list stays beside the chosen repository")
	}
	app.Settle()
	app.Screenshot("switch-repository/changes")

	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git >> id:git-commit-graph >> text:Change main.go", 10*time.Second)
	app.WaitFor("id:git-repository-limits", 3*time.Second)
	if app.Exists("id:git-base-branch-select") {
		t.Error("the base branch belongs to the workspace, but the repository offers to change it")
	}
	app.Settle()
	app.Screenshot("switch-repository/git")

	// The dialog is about api, so it goes with it, and nothing is committed in either.
	openCommit := func() {
		t.Helper()
		app.WaitFor("id:ship-menu", 10*time.Second)
		app.Press("id:ship-menu")
		app.WaitFor("id:ship-menu-commit", 3*time.Second)
		app.Press("id:ship-menu-commit")
		app.WaitFor("id:ship-commit-dialog >> id:ship-commit-file-orders.go", 5*time.Second)
	}
	openCommit()
	app.Type("id:ship-commit-msg", "Round the totals")
	app.Post(func() { st.ChooseRepository("web") })
	app.WaitForGone("id:ship-commit-dialog", 5*time.Second)
	app.WaitFor("id:btn-branch-switcher >> text:main", 10*time.Second)
	app.WaitFor("id:pane-git >> id:git-commit-graph >> text:Change prices.go", 10*time.Second)
	if got := head(api) + ", " + head(web); got != "Change main.go, Change prices.go" {
		t.Fatalf("the last commits are %s", got)
	}

	// The switcher of the header goes back, and a commit that is under way stays in api.
	app.Press("id:btn-repository-switcher")
	app.WaitFor("id:repository-choose-api", 3*time.Second)
	app.WaitFor("id:repository-choose-all", 3*time.Second)
	app.Settle()
	app.Screenshot("switch-repository/switcher")
	app.Press("id:repository-choose-api")
	app.WaitFor("id:btn-branch-switcher >> text:fix/order-totals", 10*time.Second)
	openCommit()
	app.Type("id:ship-commit-msg", "Round the totals")
	app.WaitFor("id:ship-commit-submit >> text:Commit · 3 files", 3*time.Second)
	app.Press("id:ship-commit-submit")
	app.Post(func() { st.ChooseRepository("web") })
	app.WaitUntil(15*time.Second, func() bool { return head(api) == "Round the totals" })
	app.WaitFor("id:btn-branch-switcher >> text:main", 10*time.Second)
	app.Settle()
	if app.Exists("id:ship-result >> text:Committed") {
		t.Error("web says that it was committed")
	}
	if got := fixture.ShipGitOutput(t, web, "status", "--porcelain"); got != "?? menu.txt" || head(web) != "Change prices.go" {
		t.Fatalf("web was changed too: %q, %q", got, head(web))
	}

	phone := startOn(t, d, core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	phone.WaitFor("id:tab-bar", 8*time.Second)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, shop)
	phone.Press("id:ws-row-" + shop)
	phone.WaitFor("id:thread-contact", 5*time.Second)
	phone.Press("id:thread-contact")
	phone.WaitFor("id:contact-pane-diff", 5*time.Second)
	phone.ScrollIntoView("id:contact-pane-diff")
	phone.Press("id:contact-pane-diff")
	phone.WaitFor("id:folder-repository-web", 10*time.Second)
	phone.Press("id:folder-repository-web")
	phone.WaitFor("id:folder-repository-chosen >> text:web", 10*time.Second)
	phone.WaitFor("text:menu.txt >> nth=0", 10*time.Second)
	phone.Settle()
	phone.Screenshot("switch-repository/phone-changes")
	phone.Back()
	phone.WaitFor("id:contact-pane-git", 5*time.Second)
	phone.ScrollIntoView("id:contact-pane-git")
	phone.Press("id:contact-pane-git")
	phone.WaitFor("id:phone-pane-git >> id:git-repository-limits", 5*time.Second)
	phone.WaitFor("text:Change prices.go >> nth=0", 10*time.Second)
	phone.Settle()
	phone.Screenshot("switch-repository/phone-git")
	phone.Press("id:folder-repositories-all")
	phone.WaitFor("id:folder-repository-api >> text:fix/order-totals", 5*time.Second)

	// A repository that is deleted while it is chosen gives way to the list.
	if err := os.RemoveAll(web); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { st.RefreshWorkspaceSurface(shop, folder, "") })
	app.WaitFor("text:/no longer has the repository web/", 10*time.Second)
	app.WaitFor("id:btn-folder-repositories >> text:2 repositories", 10*time.Second)
	app.WaitFor("id:pane-git >> id:folder-repository-api", 5*time.Second)
}

func startOn(t *testing.T, d *server.Daemon, size core.Size, idiom core.Idiom) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, fixture.EnglishStorage(nil), nsgotest.Size(size.Width, size.Height), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(idiom))
}

// FurtherRepositories switches a workspace that is a repository to the one in its further folder and back: the header, Changes and Git are about the chosen one, and a changed file opens from it.
func FurtherRepositories(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	folder := shopFolder(t)
	api, web := filepath.Join(folder, "api"), filepath.Join(folder, "web")
	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: web, Title: "Move the menu"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SetWorkspaceFolders(ctx, protocol.WorkspaceFoldersRequest{WorkspaceID: made.Workspace.ID, Folders: []string{api}}); err != nil {
		t.Fatal(err)
	}
	other := filepath.ToSlash(api)
	app := startOn(t, d, core.Size{Width: 1280, Height: 860}, core.IdiomDesktop)
	app.WaitFor("id:ws-row-"+made.Workspace.ID, 20*time.Second)
	app.Press("id:ws-row-" + made.Workspace.ID)
	app.WaitFor("id:btn-repository-switcher >> text:web", 10*time.Second)
	app.WaitFor("id:btn-branch-switcher >> text:main", 5*time.Second)
	app.Press("id:btn-repository-switcher")
	app.WaitFor("id:repository-choose-own", 3*time.Second)
	app.WaitFor("id:repository-choose-"+other+" >> text:api", 3*time.Second)
	if app.Exists("id:repository-choose-all") {
		t.Error("a workspace that is a repository offers a list of all")
	}
	app.Settle()
	app.Screenshot("further-repositories/switcher")
	app.Press("id:repository-choose-" + other)
	app.WaitFor("id:btn-repository-switcher >> text:api", 10*time.Second)
	app.WaitFor("id:btn-branch-switcher >> text:fix/order-totals", 5*time.Second)
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:diff-file-orders.go", 10*time.Second)
	app.Settle()
	app.Screenshot("further-repositories/changes")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git >> id:git-commit-graph >> text:Change main.go", 10*time.Second)
	app.Press("id:btn-repository-switcher")
	app.WaitFor("id:repository-choose-own", 3*time.Second)
	app.Press("id:repository-choose-own")
	app.WaitFor("id:btn-branch-switcher >> text:main", 10*time.Second)
	app.WaitFor("id:pane-git >> id:git-commit-graph >> text:Change prices.go", 10*time.Second)
}
