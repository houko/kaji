//go:build !js

package server

import (
	"context"
	"log"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// applyIssuePrompt fills a workspace request that starts from an issue, so every client (desktop, CLI, mobile) gets the same briefing: an empty InitialPrompt is rendered from the repository's issue prompt template, and an empty BranchName (for a new worktree) and Title are derived from the issue.
func (d *Daemon) applyIssuePrompt(ctx context.Context, req protocol.CreateWorkspaceRequest) protocol.CreateWorkspaceRequest {
	if req.Issue == nil {
		return req
	}
	issue := *req.Issue
	if strings.TrimSpace(req.InitialPrompt) == "" {
		req.InitialPrompt = worktree.RenderIssuePrompt(d.issuePromptTemplate(ctx, d.workspaceRequestDir(req)), issue)
	}
	if req.CreateWorktree && strings.TrimSpace(req.BranchName) == "" {
		req.BranchName = worktree.IssueBranchName(issue)
	}
	if strings.TrimSpace(req.Title) == "" {
		req.Title = worktree.IssueWorkspaceTitle(issue)
		req.TitleSource = protocol.TitleSourceAuto
	}
	return req
}

// workspaceRequestDir is the checkout a workspace request starts from: its cwd, else its project's path.
func (d *Daemon) workspaceRequestDir(req protocol.CreateWorkspaceRequest) string {
	if req.Cwd != "" || req.ProjectID == "" {
		return req.Cwd
	}
	if p, ok, _ := d.store.GetProject(req.ProjectID); ok {
		return p.Path
	}
	return ""
}

// issuePromptTemplate resolves the issue prompt template at the root of the checkout containing dir. A config that fails to parse falls back to the default template, so a broken kaji.yaml does not block starting work on an issue.
func (d *Daemon) issuePromptTemplate(ctx context.Context, dir string) string {
	if dir == "" {
		return worktree.DefaultIssuePrompt
	}
	root := dir
	if r, err := d.git.RepoRoot(ctx, dir); err == nil {
		root = r
	}
	tmpl, _, err := worktree.LoadIssuePrompt(root, func(rel string) bool { return d.git.IsPrivateFile(ctx, root, rel) })
	if err != nil {
		log.Printf("issue prompt: %v; using the default prompt", err)
	}
	return tmpl
}
