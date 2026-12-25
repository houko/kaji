//go:build !js

package workspaces

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceStatusLineage drives status comments, parent workspaces and provenance: comment lines in the sidebar and Fleet, the nested tree with its disclosure, the provenance badge, the provenance filters, editing the comment in the details dialog, and archiving a parent with its nested workspaces.
func WorkspaceStatusLineage(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dial := func(clientType protocol.ClientType) *client.Client {
		cl := client.New(client.Options{URL: d.WSURL(), ClientType: clientType}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}
	desktop, cli, phone := dial(protocol.ClientDesktop), dial(protocol.ClientCLI), dial(protocol.ClientMobile)

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "lineage-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	fixture.RunGitT(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(repo+"/README.md", []byte("# Checkout service\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", ".")
	fixture.RunGitT(t, repo, "commit", "-q", "-m", "init")

	create := func(cl *client.Client, req protocol.CreateWorkspaceRequest) protocol.Workspace {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatalf("create %s: %v", req.Title, err)
		}
		return res.Workspace
	}
	lead := create(desktop, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Auth retry fix"})
	retry := create(desktop, protocol.CreateWorkspaceRequest{ProjectID: lead.ProjectID, Title: "Retry backoff", CreateWorktree: true, BranchName: "fix/retry-backoff", ParentWorkspaceID: lead.ID})
	chain := create(cli, protocol.CreateWorkspaceRequest{ProjectID: lead.ProjectID, Title: "Credential chain tests", CreateWorktree: true, BranchName: "test/credential-chain", ParentWorkspaceID: lead.ID})
	triage := create(phone, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Triage login report"})
	if chain.CreatedBy != protocol.ProvenanceCLI || triage.CreatedBy != protocol.ProvenanceOtherClient || lead.CreatedBy != protocol.ProvenanceUser {
		t.Fatalf("provenance: lead %q chain %q triage %q", lead.CreatedBy, chain.CreatedBy, triage.CreatedBy)
	}
	setComment := func(id, comment string, board protocol.WorkspaceBoardStatus) {
		t.Helper()
		if _, err := cli.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: id, Comment: &comment, BoardStatus: &board}); err != nil {
			t.Fatal(err)
		}
	}
	setComment(lead.ID, "Workers split: backoff and credential chain", protocol.BoardInProgress)
	setComment(retry.ID, "Reproduced the 401 loop; testing jittered backoff", protocol.BoardInProgress)
	setComment(chain.ID, "Blocked: needs a staging token", protocol.BoardTodo)
	workspace := func(id string) protocol.Workspace {
		list, err := desktop.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.ID == id {
				return w
			}
		}
		t.Fatalf("workspace %s not found", id)
		return protocol.Workspace{}
	}

	// Grouped by project, the sidebar nests the workers under the lead, shows each comment under its title and, with Display > Source, marks the CLI and phone workspaces.
	fixture.SidebarOption(app, "sidebar-group-project")
	fixture.SidebarOption(app, "sidebar-display", "sidebar-show-source")
	app.WaitFor("id:ws-comment-"+chain.ID, 10*time.Second)
	if got := app.Find("id:ws-comment-" + retry.ID).Text; got != "Reproduced the 401 loop; testing jittered backoff" {
		t.Fatalf("sidebar comment %q", got)
	}
	app.WaitFor("id:ws-tree-toggle-"+lead.ID, 3*time.Second)
	app.WaitFor("id:ws-provenance-"+chain.ID, 3*time.Second)
	app.WaitFor("id:ws-provenance-"+triage.ID, 3*time.Second)
	if app.Exists("id:ws-provenance-" + lead.ID) {
		t.Fatal("a workspace created in the app shows a provenance badge")
	}
	app.Settle()
	app.Screenshot("lineage-01-sidebar-tree")

	// Hovering the badge says where the workspace came from. Under -target macos the tooltip of a view inside the row's button does not open from a synthesized hover, so only headless runs check it.
	if nsgotest.Target() == "" {
		app.Hover("id:ws-provenance-" + chain.ID)
		app.WaitFor("text:Created from the CLI", 3*time.Second)
		app.Screenshot("lineage-02-provenance-hover")
		app.HoverOut()
	}

	// The disclosure folds the nested workspaces away and back.
	app.Press("id:ws-tree-toggle-" + lead.ID)
	app.WaitForGone("id:ws-row-"+retry.ID, 3*time.Second)
	app.WaitForGone("id:ws-row-"+chain.ID, 3*time.Second)
	app.Press("id:ws-tree-toggle-" + lead.ID)
	app.WaitFor("id:ws-row-"+retry.ID, 3*time.Second)

	// The list's options hide CLI-created workspaces until the filter is turned off again.
	app.Press("id:sidebar-options")
	app.WaitFor("id:sidebar-hide-cli", 3*time.Second)
	app.Screenshot("lineage-03-filter-menu")
	app.Press("id:sidebar-hide-cli")
	app.WaitForGone("id:ws-row-"+chain.ID, 3*time.Second)
	app.Find("id:ws-row-" + triage.ID)
	app.Press("id:sidebar-options")
	app.WaitFor("id:sidebar-hide-cli", 3*time.Second)
	app.Press("id:sidebar-hide-cli")
	app.WaitFor("id:ws-row-"+chain.ID, 3*time.Second)

	// The details dialog edits the comment and says where the workspace came from.
	app.RightClick("id:ws-row-" + chain.ID)
	app.Press("id:ws-menu-rename-" + chain.ID)
	app.WaitFor("id:workspace-comment-input", 3*time.Second)
	app.WaitFor("text:Created from the CLI · Nested under Auth retry fix", 3*time.Second)
	app.Clear("id:workspace-comment-input")
	app.Type("id:workspace-comment-input", "Staging token granted; running the chain tests")
	app.Screenshot("lineage-04-details-dialog")
	app.Press("id:workspace-rename-save")
	app.WaitForGone("id:workspace-comment-input", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		w := workspace(chain.ID)
		return w.Comment == "Staging token granted; running the chain tests" && w.CommentUpdatedAt != nil
	})
	app.WaitUntil(3*time.Second, func() bool {
		return app.Find("id:ws-comment-"+chain.ID).Text == "Staging token granted; running the chain tests"
	})

	// Renaming in the dialog leaves alone a comment a session wrote while the dialog was open.
	app.RightClick("id:ws-row-" + retry.ID)
	app.Press("id:ws-menu-rename-" + retry.ID)
	app.WaitFor("id:workspace-comment-input", 3*time.Second)
	setComment(retry.ID, "Jittered backoff passes; opening a PR", protocol.BoardInReview)
	app.WaitUntil(3*time.Second, func() bool {
		return app.Find("id:ws-comment-"+retry.ID).Text == "Jittered backoff passes; opening a PR"
	})
	app.Clear("id:workspace-rename-input")
	app.Type("id:workspace-rename-input", "Retry backoff (jitter)")
	app.Press("id:workspace-rename-save")
	app.WaitForGone("id:workspace-comment-input", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return workspace(retry.ID).Title == "Retry backoff (jitter)" })
	if got := workspace(retry.ID).Comment; got != "Jittered backoff passes; opening a PR" {
		t.Fatalf("renaming overwrote the session's comment with the dialog's stale copy: %q", got)
	}

	// Fleet shows the comments on its lanes and Kanban cards.
	app.Press("id:nav-fleet")
	app.WaitFor("id:fleet-comment-"+retry.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("lineage-05-fleet-lanes")
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("id:kanban-comment-"+chain.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("lineage-06-fleet-kanban")

	// Archiving the lead with its nested workspaces archives all three and leaves the phone workspace.
	app.RightClick("id:ws-row-" + lead.ID)
	app.Press("id:ws-menu-more-" + lead.ID)
	app.WaitFor("id:ws-menu-archive-tree-"+lead.ID, 3*time.Second)
	app.Press("id:ws-menu-archive-tree-" + lead.ID)
	app.WaitUntil(10*time.Second, func() bool {
		return workspace(lead.ID).Archived && workspace(retry.ID).Archived && workspace(chain.ID).Archived
	})
	if workspace(triage.ID).Archived {
		t.Fatal("archiving the lead's tree archived an unrelated workspace")
	}
}
