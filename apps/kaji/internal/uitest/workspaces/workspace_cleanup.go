//go:build !js

package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func cleanupGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := fixture.FastGitCommand(dir, true, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func cleanupWrite(t *testing.T, path string, size int, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := []byte(body)
	if size > 0 {
		data = make([]byte, size)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// seedCleanupWorkspaces creates six demo worktrees on a daemon at home, then rewrites their records the way weeks of use would leave them: last activity days ago, and a merged pull request the PR poller stored. It returns the workspaces by title and the main checkout.
func seedCleanupWorkspaces(t *testing.T, home string) (map[string]protocol.Workspace, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	repo := seedSharedDirsRepo(t)
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "acme-store"})
	if err != nil {
		t.Fatal(err)
	}
	byTitle := map[string]protocol.Workspace{}
	for _, title := range []string{"checkout-redesign", "search-index", "payment-retry", "pricing-page", "invoice-export", "docs-refresh"} {
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Title: title, CreateWorktree: true, BranchName: "feat/" + title, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		byTitle[title] = resp.Workspace
	}
	// checkout-redesign: merged into main; search-index: one unpushed commit; payment-retry: uncommitted edits; pricing-page: an edited .env only it holds; invoice-export: a repository in an ignored folder with a commit that is nowhere else.
	merged := byTitle["checkout-redesign"].Cwd
	cleanupWrite(t, filepath.Join(merged, "src", "checkout.ts"), 0, "export const checkout = 'v2'\n")
	cleanupGit(t, merged, "add", "-A")
	cleanupGit(t, merged, "commit", "-m", "feat: redesign checkout")
	cleanupGit(t, repo, "merge", "--no-ff", "-m", "Merge pull request #42", "feat/checkout-redesign")
	cleanupWrite(t, filepath.Join(merged, "node_modules", "react-dom", "index.js"), 3<<20, "")
	search := byTitle["search-index"].Cwd
	cleanupWrite(t, filepath.Join(search, "src", "search.ts"), 0, "export const index = []\n")
	cleanupGit(t, search, "add", "-A")
	cleanupGit(t, search, "commit", "-m", "feat: search index")
	cleanupWrite(t, filepath.Join(search, "node_modules", "lunr", "index.js"), 5<<20, "")
	cleanupWrite(t, filepath.Join(byTitle["payment-retry"].Cwd, "README.md"), 0, "# Acme Store\n\nRetry failed payments.\n")
	cleanupWrite(t, filepath.Join(byTitle["pricing-page"].Cwd, ".env"), 0, "API_URL=http://localhost:4000\n")
	cleanupWrite(t, filepath.Join(byTitle["pricing-page"].Cwd, "node_modules", "stripe", "index.js"), 1<<20, "")
	invoices := byTitle["invoice-export"].Cwd
	cleanupGit(t, invoices, "init", "-q", "node_modules/pdf-writer")
	cleanupWrite(t, filepath.Join(invoices, "node_modules", "pdf-writer", "index.js"), 0, "export const write = () => {}\n")
	cleanupGit(t, filepath.Join(invoices, "node_modules", "pdf-writer"), "add", "-A")
	cleanupGit(t, filepath.Join(invoices, "node_modules", "pdf-writer"), "commit", "-m", "feat: write tables")

	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetWorkspaceCleanupRules(protocol.WorkspaceCleanupRules{Merged: true, WorkspaceCleanupConfig: protocol.WorkspaceCleanupConfig{Inactive: protocol.WorkspaceCleanupInactiveRule{Days: 14, Action: protocol.CleanupDelete}}})
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	_ = cl.Close()
	d.Close()

	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	age := map[string]int{"checkout-redesign": 3, "search-index": 21, "payment-retry": 30, "pricing-page": 18, "invoice-export": 16, "docs-refresh": 0}
	for title, ws := range byTitle {
		cur, ok, err := st.GetWorkspace(ws.ID)
		if err != nil || !ok {
			t.Fatalf("workspace %s: %v", title, err)
		}
		cur.CreatedAt = time.Now().Add(-time.Duration(age[title])*24*time.Hour - 2*time.Hour)
		if title == "checkout-redesign" {
			cur.CheckoutStatus = &protocol.CheckoutStatus{Cwd: cur.Cwd, IsGitRepo: true, Branch: cur.Branch, BaseBranch: "main", HeadSHA: cleanupGit(t, merged, "rev-parse", "HEAD"),
				PullRequest: &protocol.PullRequestInfo{Number: 42, Title: "Redesign checkout", State: "merged", URL: "https://example.test/acme/store/pull/42"}}
		}
		if _, err := st.SaveWorkspace(cur); err != nil {
			t.Fatal(err)
		}
		byTitle[title] = cur
	}
	return byTitle, repo
}

func WorkspaceCleanupVisual(t *testing.T) {
	home := t.TempDir()
	byTitle, repo := seedCleanupWorkspaces(t, home)
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	// Pin English so the selectors and screenshots do not depend on the host locale.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1360, 860), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)
	// Wait for the first refresh, which lists the workspaces on Home, before going to Fleet.
	app.WaitFor("id:home-surface >> id:home-list", 30*time.Second)
	row := func(title string) string { return "id:cleanup-row-" + byTitle[title].ID }

	// 1. Projects' Cleanup tab, which Fleet links to, previews every worktree with its verdict and evidence, and fills in sizes as the scan measures them.
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.Press("id:fleet-open-cleanup")
	app.WaitFor("id:screen-projects >> id:fleet-cleanup", 3*time.Second)
	for title := range byTitle {
		app.WaitFor(row(title), 15*time.Second)
	}
	app.WaitFor("text:PR merged", 5*time.Second)
	app.WaitFor("text:Inactive · Unpushed commits", 5*time.Second)
	app.WaitFor("text:Inactive · Uncommitted changes", 5*time.Second)
	app.WaitFor("text:Inactive · 1 local file not in the main checkout: .env", 10*time.Second)
	app.WaitFor("text:Inactive · Unsaved work in another repository: node_modules/pdf-writer", 10*time.Second)
	app.WaitFor("text:Inactive rule in 14 days", 5*time.Second)
	app.WaitFor("text:Measure disk usage", 20*time.Second)
	// Size and reclaimable both read 3.0 MB for the merged worktree, so the text is not unique.
	app.WaitUntil(5*time.Second, func() bool { return slices.Contains(app.Texts(), "3.0 MB") })
	app.Settle()
	app.Screenshot("after-01-cleanup-preview")

	// 2. Facet chips narrow the table.
	app.Press("id:cleanup-facet-merged")
	app.WaitForGone(row("search-index"), 3*time.Second)
	app.WaitFor(row("checkout-redesign"), 3*time.Second)
	app.Press("id:cleanup-facet-merged")
	app.WaitFor(row("search-index"), 3*time.Second)

	// 3. Cleaning up picked rows asks first, naming the work deleting them would lose.
	app.Press("id:cleanup-select-" + byTitle["checkout-redesign"].ID)
	app.Press("id:cleanup-select-" + byTitle["search-index"].ID)
	app.WaitFor("text:Clean up 2 selected", 3*time.Second)
	app.Press("id:cleanup-selected")
	app.WaitFor("id:bulk-archive-dialog", 10*time.Second)
	app.WaitFor("text:search-index: 1 unpushed commit", 3*time.Second)
	app.Settle()
	app.Screenshot("after-02-cleanup-confirm")

	// 4. Confirming removes both worktrees and deletes the merged branch; git keeps the unmerged one for review.
	app.Press("id:bulk-archive-confirm")
	app.WaitForGone(row("checkout-redesign"), 30*time.Second)
	app.WaitForGone(row("search-index"), 10*time.Second)
	for _, title := range []string{"checkout-redesign", "search-index"} {
		if _, err := os.Stat(byTitle[title].Cwd); !os.IsNotExist(err) {
			t.Fatalf("%s worktree still on disk: %v", title, err)
		}
	}
	app.WaitFor("id:cleanup-review-branches", 5*time.Second)
	app.Press("id:cleanup-review-branches")
	app.WaitFor("id:cleanup-kept-branches-dialog", 3*time.Second)
	app.WaitFor("id:cleanup-kept-branch-"+byTitle["search-index"].ID, 3*time.Second)
	app.Press("id:cleanup-kept-branch-pick-" + byTitle["search-index"].ID)
	app.WaitFor("text:Delete 1 branch", 3*time.Second)
	app.Settle()
	app.Screenshot("after-03-kept-branches")
	app.Press("id:cleanup-kept-branches-delete")
	app.WaitForGone("id:cleanup-kept-branches-dialog", 10*time.Second)
	if out := cleanupGit(t, repo, "branch", "--list", "feat/checkout-redesign", "feat/search-index"); out != "" {
		t.Fatalf("branches left after cleanup and review: %q", out)
	}
	if out := cleanupGit(t, repo, "branch", "--list", "feat/payment-retry"); out == "" {
		t.Fatal("cleanup touched a workspace nobody picked")
	}

	// 5. The rules live in Settings, and a project can opt out or set its own.
	fixture.OpenSettingsSection(app, "worktrees")
	app.WaitFor("id:settings-cleanup-merged", 5*time.Second)
	app.WaitFor("text:After 14 days", 3*time.Second)
	app.Settle()
	app.Screenshot("after-04-cleanup-rules")
	fixture.OpenFromMore(app, "nav-projects")
	app.Press("id:projects-tab-projects")
	// Projects opened from the journal list them on a shelf; the project's own settings open from its card.
	app.Press("id:projects-row-" + byTitle["payment-retry"].ProjectID)
	app.WaitFor("id:projects-cleanup-mode", 5*time.Second)
	app.Press("id:projects-cleanup-mode")
	app.Press("text:Custom rules")
	app.WaitFor("id:projects-cleanup-merged", 3*time.Second)
	app.WaitFor("id:projects-cleanup-keep-when", 3*time.Second)
	app.Settle()
	app.Screenshot("after-05-project-cleanup-override")
}
