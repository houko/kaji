//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CheckPRNumber refuses a --pr-number that was given but names no pull request, which would otherwise count as not given.
func CheckPRNumber(flags *pflag.FlagSet, number int) error {
	if flags.Changed("pr-number") && number <= 0 {
		return errors.New("--pr-number must be positive")
	}
	return nil
}

// WorkspaceRequest converts the run/workspace isolation flags into a CreateWorkspaceRequest, validating Paseo's flag combinations. isolationFlag and modeFlag are what the calling command names its flags for isolation and mode, for the errors.
func WorkspaceRequest(isolationFlag, modeFlag, cwd, title, isolation, mode, slug, newBranch, base, branch string, prNumber int) (protocol.CreateWorkspaceRequest, error) {
	req := protocol.CreateWorkspaceRequest{Cwd: cwd, Title: title}
	hasWorktreeOpts := mode != "" || slug != "" || newBranch != "" || base != "" || branch != "" || prNumber > 0
	switch isolation {
	case "", "local":
		if hasWorktreeOpts {
			return req, fmt.Errorf("worktree options require %s worktree", isolationFlag)
		}
		return req, nil
	case "worktree":
	default:
		return req, fmt.Errorf("unsupported workspace kind %q (use local or worktree)", isolation)
	}
	req.CreateWorktree = true
	req.WorktreeSlug = slug
	if mode == "" {
		switch {
		case prNumber > 0:
			mode = "checkout-pr"
		case branch != "":
			mode = "checkout-branch"
		default:
			mode = "branch-off"
		}
	}
	switch mode {
	case "branch-off":
		if branch != "" || prNumber > 0 {
			return req, fmt.Errorf("--branch and --pr-number are not used with %s branch-off", modeFlag)
		}
		req.BranchName = newBranch
		req.BaseBranch = base
	case "checkout-branch":
		if branch == "" {
			return req, fmt.Errorf("%s checkout-branch requires --branch", modeFlag)
		}
		if newBranch != "" || base != "" || prNumber > 0 {
			return req, fmt.Errorf("--new-branch, --base and --pr-number are not used with %s checkout-branch", modeFlag)
		}
		req.BranchName = branch
		req.WorktreeAction = protocol.WorktreeActionCheckout
	case "checkout-pr":
		if prNumber <= 0 {
			return req, fmt.Errorf("%s checkout-pr requires --pr-number", modeFlag)
		}
		if branch != "" || base != "" {
			return req, fmt.Errorf("--branch and --base are not used with %s checkout-pr", modeFlag)
		}
		req.PRNumber = prNumber
		// A daemon that knows only the bare number as a branch to fetch takes the source, which holds a fork back until it is trusted.
		req.WorktreeAction = protocol.WorktreeActionCheckout
		req.CheckoutSource = &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: prNumber}
		req.BranchName = newBranch
	default:
		return req, fmt.Errorf("unsupported %s %q (use branch-off, checkout-branch or checkout-pr)", modeFlag, mode)
	}
	return req, nil
}

// WarnUntrusted says that the setup and scripts of a new workspace wait for `kaji pr trust`, when it is a checkout from outside the repository.
func WarnUntrusted(ws protocol.Workspace) {
	if src := ws.UntrustedSource; src != nil {
		fmt.Fprintf(os.Stderr, "Scripts are blocked for PR #%d from %s; run `kaji pr trust %s` to allow them\n", src.Number, src.HeadRepository, ws.ID+OnArg())
	}
}

// NoteOtherBranch says that the new workspace ws is on a branch of its own rather than on the one asked for, which another checkout has.
func NoteOtherBranch(req protocol.CreateWorkspaceRequest, ws protocol.Workspace) {
	if req.WorktreeAction == protocol.WorktreeActionCheckout && req.CheckoutSource == nil && ws.Branch != "" && ws.Branch != req.BranchName {
		fmt.Fprintf(os.Stderr, "Branch %s is checked out elsewhere, so the workspace is on %s, a new branch at the same commit\n", req.BranchName, ws.Branch)
	}
}

func FindWorkspace(ctx context.Context, cl *client.Client, id string) (protocol.Workspace, error) {
	list, err := cl.ListWorkspaces(ctx, true)
	if err != nil {
		return protocol.Workspace{}, err
	}
	for _, w := range list {
		if w.ID == id {
			return w, nil
		}
	}
	return protocol.Workspace{}, fmt.Errorf("workspace not found: %s", id)
}

// ResolveCurrentWorkspace finds the workspace a command acts on: the explicit ID, else $KAJI_WORKSPACE_ID of the session running it, else the active workspace whose directory holds the current directory (the deepest one, so a worktree wins over its repository).
func ResolveCurrentWorkspace(ctx context.Context, cl *client.Client, explicit string) (protocol.Workspace, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return FindWorkspace(ctx, cl, explicit)
	}
	if FlagOn != "" {
		return protocol.Workspace{}, errors.New("pass --workspace to name the workspace on the host")
	}
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if id := strings.TrimSpace(os.Getenv("KAJI_WORKSPACE_ID")); id != "" && AmbientTargetsDaemon() {
		for _, w := range list {
			if w.ID == id {
				return w, nil
			}
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return protocol.Workspace{}, err
	}
	if ws, ok := deepestWorkspaceFor(list, wd); ok {
		return ws, nil
	}
	return protocol.Workspace{}, fmt.Errorf("%w; pass --workspace", errNoCurrentWorkspace)
}

var errNoCurrentWorkspace = errors.New("no workspace holds the current directory")

// CurrentProjectID is the project of the workspace this command runs in, for commands that take --project.
func CurrentProjectID(ctx context.Context, cl *client.Client) (string, error) {
	if FlagOn != "" {
		return "", errors.New("pass --project to name the project on the host")
	}
	ws, err := ResolveCurrentWorkspace(ctx, cl, "")
	if errors.Is(err, errNoCurrentWorkspace) {
		return "", fmt.Errorf("%w; pass --project", errNoCurrentWorkspace)
	}
	if err != nil {
		return "", err
	}
	if ws.ProjectID == "" {
		return "", fmt.Errorf("workspace %s has no project; pass --project", ws.ID)
	}
	return ws.ProjectID, nil
}

// deepestWorkspaceFor picks the workspace whose directory is dir or its deepest ancestor.
func deepestWorkspaceFor(list []protocol.Workspace, dir string) (protocol.Workspace, bool) {
	var best protocol.Workspace
	found := false
	for _, w := range list {
		if w.Cwd == "" {
			continue
		}
		rel, err := filepath.Rel(w.Cwd, dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if !found || len(w.Cwd) > len(best.Cwd) {
			best, found = w, true
		}
	}
	return best, found
}
