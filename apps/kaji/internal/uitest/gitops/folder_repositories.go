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

func startOn(t *testing.T, d *server.Daemon, size core.Size, idiom core.Idiom) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, fixture.EnglishStorage(nil), nsgotest.Size(size.Width, size.Height), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(idiom))
}
