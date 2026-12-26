//go:build !js

package server_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startIssueWorkspace starts a worktree workspace from issue in repo, the way the issue list's start button does, and returns it with the first prompt its session received.
func startIssueWorkspace(t *testing.T, ctx context.Context, cl *client.Client, repo string, issue protocol.ForgeIssue) (protocol.Workspace, string) {
	t.Helper()
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BaseBranch: "main", InitialSession: &protocol.SessionConfig{Provider: "demo"}, Issue: &issue})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Session == nil {
		t.Fatal("starting from an issue must create the briefed session")
	}
	tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: resp.Session.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range tl.Rows {
		if row.Item.Type == protocol.TimelineUserMessage {
			return resp.Workspace, row.Item.Text
		}
	}
	t.Fatal("the session received no prompt")
	return resp.Workspace, ""
}

func TestStartWorkspaceFromIssueUsesRepoIssuePrompt(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})

	repo := filepath.Join(t.TempDir(), "shop")
	writeTestFile(t, filepath.Join(repo, "README.md"), "shop\n")
	lifecycleGit(t, repo, "init", "-b", "main")
	lifecycleGit(t, repo, "add", ".")
	lifecycleGit(t, repo, "commit", "-m", "initial")

	issue := protocol.ForgeIssue{Provider: "github", Number: 12, Title: "Checkout crashes on empty cart", Body: "Steps: open the cart.\n", URL: "https://github.com/acme/shop/issues/12"}

	// 1. Without a repository template the daemon keeps the prompt, branch and title the desktop always used.
	ws, prompt := startIssueWorkspace(t, ctx, cl, repo, issue)
	if want := "Resolve github issue #12: Checkout crashes on empty cart\n\nSteps: open the cart."; prompt != want {
		t.Fatalf("default prompt = %q, want %q", prompt, want)
	}
	if ws.Branch != "issue-12" || ws.Title != "#12 Checkout crashes on empty cart" {
		t.Fatalf("workspace branch %q title %q", ws.Branch, ws.Title)
	}

	// 2. worktree.issuePrompt in kaji.yaml replaces it.
	writeTestFile(t, filepath.Join(repo, "kaji.yaml"), "worktree:\n  issuePrompt: |\n    Fix {{ref}} ({{url}}) with a failing test first.\n    {{title}}\n")
	lifecycleGit(t, repo, "add", "kaji.yaml")
	lifecycleGit(t, repo, "commit", "-m", "issue prompt")
	issue.Number, issue.URL = 13, "https://github.com/acme/shop/issues/13"
	_, prompt = startIssueWorkspace(t, ctx, cl, repo, issue)
	if want := "Fix #13 (https://github.com/acme/shop/issues/13) with a failing test first.\nCheckout crashes on empty cart"; prompt != want {
		t.Fatalf("shared prompt = %q, want %q", prompt, want)
	}

	// 3. A .kaji/issue-prompt that git does not ignore could come from anyone's commit, so it is not honored.
	writeTestFile(t, filepath.Join(repo, ".kaji", "issue-prompt"), "Personal: {{title}}\n")
	issue.Number = 14
	if _, prompt = startIssueWorkspace(t, ctx, cl, repo, issue); prompt != "Fix #14 (https://github.com/acme/shop/issues/13) with a failing test first.\nCheckout crashes on empty cart" {
		t.Fatalf("an unignored override must not apply: %q", prompt)
	}

	// 4. Once git-ignored and untracked it is the user's own override.
	writeTestFile(t, filepath.Join(repo, ".git", "info", "exclude"), ".kaji/\n")
	issue.Number = 15
	if _, prompt = startIssueWorkspace(t, ctx, cl, repo, issue); prompt != "Personal: Checkout crashes on empty cart" {
		t.Fatalf("local override prompt = %q", prompt)
	}
}

// A card made from an issue asks its session what a workspace started from the issue would ask.
func TestIssueCardUsesRepoIssuePrompt(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})
	repo := filepath.Join(t.TempDir(), "shop")
	writeTestFile(t, filepath.Join(repo, "kaji.yaml"), "worktree:\n  issuePrompt: |\n    Fix {{ref}} ({{url}}): {{title}}\n")
	lifecycleGit(t, repo, "init", "-b", "main")
	lifecycleGit(t, repo, "add", ".")
	lifecycleGit(t, repo, "commit", "-m", "initial")
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := cl.ListBoards(ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	issue := protocol.ForgeIssue{Provider: "github", Number: 12, Title: "Checkout crashes", Body: "Open an empty cart.", URL: "https://github.com/acme/shop/issues/12"}
	card, err := cl.AddIssueCard(ctx, protocol.BoardCard{BoardID: list[0].ID}, issue)
	if err != nil || card.Prompt != "Fix #12 (https://github.com/acme/shop/issues/12): Checkout crashes" {
		t.Fatalf("card: %+v %v", card, err)
	}
	if again, err := cl.AddIssueCard(ctx, protocol.BoardCard{BoardID: list[0].ID}, issue); err != nil || again.ID != card.ID {
		t.Fatalf("added again: %+v %v", again, err)
	}
	res, err := cl.ListBoardCards(ctx, list[0].ID)
	if err != nil || len(res.Cards) != 1 || res.Cards[0].Issue == nil || res.Cards[0].Issue.URL != issue.URL {
		t.Fatalf("cards: %+v %v", res.Cards, err)
	}
}
