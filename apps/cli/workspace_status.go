//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// newWorkspaceSetCmd checkpoints a workspace's status comment and board column (Orca `worktree set --comment --workspace-status`).
func newWorkspaceSetCmd() *cobra.Command {
	var workspaceID, comment, status string
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set the current (or --workspace) workspace's status comment and board status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := workspaceStatusRequest(cmd.Flags().Changed("comment"), comment, status)
			if err != nil {
				return err
			}
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := resolveCurrentWorkspace(ctx, cl, workspaceID)
				if err != nil {
					return err
				}
				req.WorkspaceID = ws.ID
				saved, err := cl.SetWorkspaceStatus(ctx, req)
				if err != nil {
					return err
				}
				printOutput(saved, func() { printWorkspaceStatus(saved) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&workspaceID, "workspace", "", "Workspace ID (default: $KAJI_WORKSPACE_ID, else the workspace holding the current directory)")
	f.StringVar(&comment, "comment", "", "Status comment replacing the previous one; an empty value clears it")
	f.StringVar(&status, "status", "", "Board status: todo, in_progress, in_review or done")
	return cmd
}

// newWorkspaceCurrentCmd prints the workspace this command runs in, so an agent can read the status comment before replacing it.
func newWorkspaceCurrentCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "current",
		Short: "Show the current workspace with its status comment, board status, parent and provenance",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := resolveCurrentWorkspace(ctx, cl, workspaceID)
				if err != nil {
					return err
				}
				printOutput(ws, func() { printWorkspaceStatus(ws) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID (default: $KAJI_WORKSPACE_ID, else the workspace holding the current directory)")
	return cmd
}

// workspaceStatusRequest builds the status patch: --comment applies when it was passed, even empty, and --status must name a board column.
func workspaceStatusRequest(commentSet bool, comment, status string) (protocol.WorkspaceStatusRequest, error) {
	var req protocol.WorkspaceStatusRequest
	if commentSet {
		c, err := protocol.NormalizeWorkspaceComment(comment)
		if err != nil {
			return req, err
		}
		req.Comment = &c
	}
	if status = strings.TrimSpace(status); status != "" {
		board := protocol.WorkspaceBoardStatus(strings.ReplaceAll(strings.ToLower(status), "-", "_"))
		if !protocol.ValidBoardStatus(board) {
			return req, fmt.Errorf("--status must be todo, in_progress, in_review or done, not %q", status)
		}
		req.BoardStatus = &board
	}
	if req.Comment == nil && req.BoardStatus == nil {
		return req, errors.New("pass --comment, --status or both")
	}
	return req, nil
}

// resolveCurrentWorkspace finds the workspace a command acts on: the explicit ID, else $KAJI_WORKSPACE_ID of the agent running it, else the active workspace whose directory holds the current directory (the deepest one, so a worktree wins over its repository).
func resolveCurrentWorkspace(ctx context.Context, cl *client.Client, explicit string) (protocol.Workspace, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return findWorkspace(ctx, cl, explicit)
	}
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if id := strings.TrimSpace(os.Getenv("KAJI_WORKSPACE_ID")); id != "" && ambientTargetsDaemon() {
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
	return protocol.Workspace{}, errors.New("no workspace holds the current directory; pass --workspace")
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

func printWorkspaceStatus(w protocol.Workspace) {
	fmt.Printf("workspace:  %s  %s\n", w.ID, w.Title)
	if w.BoardStatus != "" {
		fmt.Printf("status:     %s\n", w.BoardStatus)
	}
	fmt.Printf("comment:    %s\n", orDash(w.Comment))
	if w.ParentWorkspaceID != "" {
		fmt.Printf("parent:     %s\n", w.ParentWorkspaceID)
	}
	if w.CreatedBy != "" {
		fmt.Printf("created by: %s\n", w.CreatedBy)
	}
}
