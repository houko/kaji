//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// withClient dials the daemon for a short request/response command.
func withClient(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := dialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// --- project ---

func findProject(ctx context.Context, cl *client.Client, id string) (protocol.Project, error) {
	list, err := cl.ListProjects(ctx)
	if err != nil {
		return protocol.Project{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return protocol.Project{}, fmt.Errorf("project not found: %s", id)
}

func printProjects(list []protocol.Project) {
	printOutput(list, func() {
		rows := make([][]string, len(list))
		for i, p := range list {
			rows[i] = []string{p.ID, p.Name, p.Path}
		}
		printTable([]string{"PROJECT ID", "NAME", "PATH"}, rows)
	})
}

func newProjectCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Project management commands"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListProjects(ctx)
				if err != nil {
					return err
				}
				printProjects(list)
				return nil
			})
		},
	}

	createCmd := &cobra.Command{
		Use:   "create [path]",
		Short: "Register a project directory (default: current directory)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "."
			if len(args) == 1 {
				path = args[0]
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: abs})
				if err != nil {
					return err
				}
				printProjects([]protocol.Project{p})
				return nil
			})
		},
	}

	var resetName bool
	renameCmd := &cobra.Command{
		Use:   "rename <project-id> [name]",
		Short: "Set a project's display name (--reset uses the directory name)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 2 {
				name = strings.TrimSpace(args[1])
			}
			if resetName == (name != "") {
				return errors.New("provide either a new name or --reset")
			}
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				if resetName {
					p, err := findProject(ctx, cl, args[0])
					if err != nil {
						return err
					}
					name = filepath.Base(p.Path)
				}
				p, err := cl.RenameProject(ctx, args[0], name)
				if err != nil {
					return err
				}
				printProjects([]protocol.Project{p})
				return nil
			})
		},
	}
	renameCmd.Flags().BoolVar(&resetName, "reset", false, "Clear the custom name and use the directory name")

	deleteCmd := &cobra.Command{
		Use:   "delete <project-id>",
		Short: "Delete a project and archive its workspaces (worktrees stay on disk)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				if _, err := findProject(ctx, cl, args[0]); err != nil {
					return err
				}
				wss, err := cl.ListWorkspaces(ctx, false)
				if err != nil {
					return err
				}
				archived := 0
				for _, w := range wss {
					if w.ProjectID != args[0] || w.Archived {
						continue
					}
					if _, err := cl.ArchiveWorkspace(ctx, w.ID, false, false); err != nil {
						return fmt.Errorf("archive workspace %s: %w", w.ID, err)
					}
					archived++
				}
				if err := cl.RemoveProject(ctx, args[0]); err != nil {
					return err
				}
				printOutput(map[string]any{"projectId": args[0], "status": "deleted", "archivedWorkspaces": archived}, func() {
					fmt.Printf("Deleted project %s (%d workspace(s) archived)\n", args[0], archived)
				})
				return nil
			})
		},
	}

	cmd.AddCommand(lsCmd, createCmd, renameCmd, deleteCmd)
	return cmd
}

// --- workspace ---

func printWorkspaces(list []protocol.Workspace) {
	printOutput(list, func() {
		rows := make([][]string, len(list))
		for i, w := range list {
			rows[i] = []string{w.ID, w.Title, orDash(w.Branch), w.Cwd}
		}
		printTable([]string{"WORKSPACE ID", "TITLE", "BRANCH", "CWD"}, rows)
	})
}

func newWorkspaceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workspace", Short: "Workspace management commands"}

	var includeArchived bool
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List active workspaces",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListWorkspaces(ctx, includeArchived)
				if err != nil {
					return err
				}
				printWorkspaces(list)
				return nil
			})
		},
	}
	lsCmd.Flags().BoolVarP(&includeArchived, "all", "a", false, "Include archived workspaces")

	var path, project, title, isolation, mode, slug, newBranch, base, branch string
	var prNumber int
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace for a directory, optionally in a new git worktree",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd := path
			if cwd == "" && project == "" {
				cwd, _ = os.Getwd()
			}
			if cwd != "" {
				abs, err := filepath.Abs(cwd)
				if err != nil {
					return err
				}
				cwd = abs
			}
			if isolation == "" && (mode != "" || slug != "" || newBranch != "" || base != "" || branch != "" || prNumber > 0) {
				isolation = "worktree"
			}
			req, err := workspaceRequest(cwd, title, isolation, mode, slug, newBranch, base, branch, prNumber)
			if err != nil {
				return err
			}
			req.ProjectID = project
			return withClient(2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.CreateWorkspace(ctx, req)
				if err != nil {
					return err
				}
				printWorkspaces([]protocol.Workspace{resp.Workspace})
				return nil
			})
		},
	}
	cf := createCmd.Flags()
	cf.StringVar(&path, "path", "", "Local directory (default: current, or the project's path with --project)")
	cf.StringVar(&project, "project", "", "Existing project ID")
	cf.StringVar(&title, "title", "", "Workspace title")
	cf.StringVar(&isolation, "isolation", "", "local or worktree (implied by worktree options)")
	cf.StringVar(&mode, "mode", "", "Worktree mode: branch-off, checkout-branch or checkout-pr")
	cf.StringVar(&slug, "worktree-slug", "", "Managed worktree directory slug")
	cf.StringVar(&newBranch, "new-branch", "", "New branch name (branch-off)")
	cf.StringVar(&base, "base", "", "Base ref (branch-off)")
	cf.StringVar(&branch, "branch", "", "Existing branch (checkout-branch)")
	cf.IntVar(&prNumber, "pr-number", 0, "Pull request number (checkout-pr)")

	var resetTitle bool
	renameCmd := &cobra.Command{
		Use:   "rename <workspace-id> [title]",
		Short: "Set a workspace's title (--reset reverts to the branch or directory name)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			newTitle := ""
			if len(args) == 2 {
				newTitle = strings.TrimSpace(args[1])
			}
			if resetTitle == (newTitle != "") {
				return errors.New("provide either a new title or --reset")
			}
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				if resetTitle {
					w, err := findWorkspace(ctx, cl, args[0])
					if err != nil {
						return err
					}
					newTitle = w.Branch
					if newTitle == "" {
						newTitle = filepath.Base(w.Cwd)
					}
				}
				w, err := cl.RenameWorkspace(ctx, args[0], newTitle)
				if err != nil {
					return err
				}
				printWorkspaces([]protocol.Workspace{w})
				return nil
			})
		},
	}
	renameCmd.Flags().BoolVar(&resetTitle, "reset", false, "Revert to the branch or directory name")

	var force bool
	archiveCmd := &cobra.Command{
		Use:   "archive <workspace-id>",
		Short: "Archive a workspace and remove its worktree unless it has uncommitted changes",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				w, err := cl.ArchiveWorkspace(ctx, args[0], true, force)
				if err != nil {
					return err
				}
				printOutput(w, func() { fmt.Printf("Archived workspace %s\n", w.ID) })
				return nil
			})
		},
	}
	archiveCmd.Flags().BoolVar(&force, "force", false, "Remove the worktree even if it has uncommitted changes")

	cmd.AddCommand(lsCmd, createCmd, renameCmd, archiveCmd)
	return cmd
}

// --- permit ---

type pendingPermission struct {
	ID          string `json:"id"`
	AgentID     string `json:"agentId"`
	Tool        string `json:"tool"`
	Description string `json:"description"`
}

func collectPermissions(agents []protocol.AgentSnapshot) []pendingPermission {
	var out []pendingPermission
	for _, a := range agents {
		for _, p := range a.PendingPermissions {
			out = append(out, pendingPermission{
				ID:          p.ID,
				AgentID:     a.ID,
				Tool:        p.ToolName,
				Description: firstNonEmpty(p.Description, p.Command, p.FilePath, p.Title),
			})
		}
	}
	return out
}

// selectPermissions picks the requests to answer: all of them, or the one matching reqID (exact or prefix).
func selectPermissions(pending []protocol.AgentPermissionRequest, reqID string, all bool) ([]protocol.AgentPermissionRequest, error) {
	if all || reqID == "" {
		return pending, nil
	}
	for _, p := range pending {
		if p.ID == reqID || strings.HasPrefix(p.ID, reqID) {
			return []protocol.AgentPermissionRequest{p}, nil
		}
	}
	ids := make([]string, len(pending))
	for i, p := range pending {
		ids[i] = p.ID
	}
	return nil, fmt.Errorf("permission request not found: %s (available: %s)", reqID, strings.Join(ids, ", "))
}

type permitResult struct {
	RequestID string `json:"requestId"`
	AgentID   string `json:"agentId"`
	Tool      string `json:"tool"`
	Result    string `json:"result"`
}

func respondPermissions(agentRef, reqID string, all bool, build func(last bool) protocol.PermissionResponseRequest, result string) error {
	return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
		a, err := resolveAgent(ctx, cl, agentRef)
		if err != nil {
			return err
		}
		if len(a.PendingPermissions) == 0 {
			return fmt.Errorf("no pending permissions for agent %s", a.ID)
		}
		targets, err := selectPermissions(a.PendingPermissions, reqID, all)
		if err != nil {
			return err
		}
		var results []permitResult
		for i, p := range targets {
			// Interrupting stops the turn and cancels every other pending request, so only the last response carries it.
			req := build(i == len(targets)-1)
			req.AgentID = a.ID
			req.PermissionID = p.ID
			if err := cl.ResolvePermission(ctx, req); err != nil {
				return fmt.Errorf("respond to %s: %w (use \"kaji permit ls\" to check whether it is still pending)", p.ID, err)
			}
			results = append(results, permitResult{RequestID: p.ID, AgentID: a.ID, Tool: p.ToolName, Result: result})
		}
		printOutput(results, func() {
			rows := make([][]string, len(results))
			for i, r := range results {
				rows[i] = []string{r.RequestID, r.AgentID, r.Tool, r.Result}
			}
			printTable([]string{"REQUEST ID", "AGENT", "TOOL", "RESULT"}, rows)
		})
		return nil
	})
}

func newPermitCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "permit", Short: "Manage pending agent permission requests"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List all pending permissions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				agents, err := cl.ListAgents(ctx, "", true)
				if err != nil {
					return err
				}
				items := collectPermissions(agents)
				printOutput(items, func() {
					if len(items) == 0 {
						fmt.Println("No pending permissions.")
						return
					}
					rows := make([][]string, len(items))
					for i, p := range items {
						rows[i] = []string{p.AgentID, p.ID, p.Tool, oneLine(orDash(p.Description), 60)}
					}
					printTable([]string{"AGENT", "REQ_ID", "TOOL", "DESCRIPTION"}, rows)
				})
				return nil
			})
		},
	}

	var allowAll, always bool
	var input string
	allowCmd := &cobra.Command{
		Use:   "allow <agent-id> [permission-id]",
		Short: "Allow a pending permission (all pending ones when no ID is given)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var updated map[string]any
			if input != "" {
				if err := json.Unmarshal([]byte(input), &updated); err != nil {
					return fmt.Errorf("invalid JSON for --input: %w", err)
				}
			}
			reqID := ""
			if len(args) == 2 {
				reqID = args[1]
			}
			decision := protocol.PermissionAllowOnce
			if always {
				decision = protocol.PermissionAllowAlways
			}
			return respondPermissions(args[0], reqID, allowAll, func(bool) protocol.PermissionResponseRequest {
				return protocol.PermissionResponseRequest{Decision: decision, UpdatedInput: updated}
			}, "allowed")
		},
	}
	allowCmd.Flags().BoolVar(&allowAll, "all", false, "Allow all pending permissions for this agent")
	allowCmd.Flags().StringVar(&input, "input", "", "Modified tool input parameters (JSON object)")
	allowCmd.Flags().BoolVar(&always, "always", false, "Allow this tool for the rest of the session")

	var denyAll, interrupt bool
	var message string
	denyCmd := &cobra.Command{
		Use:   "deny <agent-id> [permission-id]",
		Short: "Deny a pending permission",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) < 2 && !denyAll {
				return errors.New("permission ID is required unless --all is specified")
			}
			reqID := ""
			if len(args) == 2 {
				reqID = args[1]
			}
			return respondPermissions(args[0], reqID, denyAll, func(last bool) protocol.PermissionResponseRequest {
				return protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny, Message: message, Interrupt: interrupt && last}
			}, "denied")
		},
	}
	denyCmd.Flags().BoolVar(&denyAll, "all", false, "Deny all pending permissions for this agent")
	denyCmd.Flags().StringVar(&message, "message", "", "Denial reason passed to the agent")
	denyCmd.Flags().BoolVar(&interrupt, "interrupt", false, "Stop the agent after denial")

	cmd.AddCommand(lsCmd, allowCmd, denyCmd)
	return cmd
}
