//go:build !js

package projectcmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
	cmdutil.PrintOutput(list, func() {
		rows := make([][]string, len(list))
		for i, p := range list {
			rows[i] = []string{p.ID, p.Name, p.Path}
		}
		cmdutil.PrintTable([]string{"PROJECT ID", "NAME", "PATH"}, rows)
	})
}

func NewProjectCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Project management commands"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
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
		Use:     "add [path]",
		Aliases: []string{"create"},
		Short:   "Register a project directory (default: current directory)",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			abs, err := cmdutil.WorkingDir(path)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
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
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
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
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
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
				cmdutil.PrintOutput(map[string]any{"projectId": args[0], "status": "deleted", "archivedWorkspaces": archived}, func() {
					fmt.Printf("Deleted project %s (%d workspace(s) archived)\n", args[0], archived)
				})
				return nil
			})
		},
	}

	cmd.AddCommand(lsCmd, createCmd, renameCmd, deleteCmd)
	addProjectImportCommands(cmd)
	addProjectShellCommands(cmd)
	addProjectSettingsCommands(cmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

// --- workspace ---

func printWorkspaces(list []protocol.Workspace) {
	cmdutil.PrintOutput(list, func() {
		rows := make([][]string, len(list))
		for i, w := range list {
			rows[i] = []string{w.ID, w.Title, cmdutil.OrDash(w.Branch), w.Cwd}
		}
		cmdutil.PrintTable([]string{"WORKSPACE ID", "TITLE", "BRANCH", "CWD"}, rows)
		for _, w := range list {
			if w.WorktreeRemovalError != nil {
				fmt.Fprintf(os.Stderr, "\n%s: %s\n", w.ID, worktreeRemovalNote(w.ID, *w.WorktreeRemovalError))
			}
		}
	})
}

// worktreeRemovalNote says why the worktree of an archived workspace is still on disk and how to try again.
func worktreeRemovalNote(workspaceID string, e protocol.WorktreeRemovalError) string {
	what := "the worktree could not be deleted"
	if e.Partial {
		what = "the worktree could not be deleted completely, some of its files may be gone"
	}
	retry := "kaji workspace archive " + workspaceID + cmdutil.OnArg() + " --remove-worktree"
	if e.Force {
		retry += " --force"
	}
	return fmt.Sprintf("%s: %s\nTry again with: %s", what, strings.TrimSpace(e.Message), retry)
}

func NewWorkspaceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workspace", Short: "Workspace management commands"}

	var includeArchived bool
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List active workspaces",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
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

	var path, project, title, isolation, mode, slug, newBranch, base, branch, parent string
	var prNumber int
	var issue issueStart
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace for a directory, optionally in a new git worktree",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := issue.check(); err != nil {
				return err
			}
			if err := cmdutil.CheckPRNumber(cmd.Flags(), prNumber); err != nil {
				return err
			}
			cwd := path
			if cwd != "" || project == "" {
				abs, err := cmdutil.WorkingDir(cwd)
				if err != nil {
					return err
				}
				cwd = abs
			}
			if isolation == "" && (mode != "" || slug != "" || newBranch != "" || base != "" || branch != "" || prNumber > 0 || issue.issue.Ref != "") {
				isolation = "worktree"
			}
			req, err := cmdutil.WorkspaceRequest("--isolation", "--mode", cwd, title, isolation, mode, slug, newBranch, base, branch, prNumber)
			if err != nil {
				return err
			}
			req.ProjectID = project
			req.ParentWorkspaceID = strings.TrimSpace(parent)
			return cmdutil.WithClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				req.CallerSessionID = cmdutil.ResolveCallerSessionID(ctx, cl)
				if issue.issue.Ref != "" {
					if err := issue.apply(ctx, cl, &req); err != nil {
						return err
					}
				}
				resp, err := cl.CreateWorkspace(ctx, req)
				if err != nil {
					return err
				}
				printWorkspaces([]protocol.Workspace{resp.Workspace})
				cmdutil.NoteOtherBranch(req, resp.Workspace)
				cmdutil.WarnUntrusted(resp.Workspace)
				return issue.report(resp)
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
	cf.StringVar(&newBranch, "new-branch", "", "New branch name (branch-off), or a name for the checked-out branch (checkout-pr)")
	cf.StringVar(&base, "base", "", "Base ref (branch-off)")
	cf.StringVar(&branch, "branch", "", "Existing branch (checkout-branch)")
	cf.IntVar(&prNumber, "pr-number", 0, "Pull request number (checkout-pr)")
	cf.StringVar(&parent, "parent", "", "Nest the workspace under this workspace ID (same project)")
	issue.bind(cf)
	createCmd.MarkFlagsMutuallyExclusive("issue", "pr-number")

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
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				// An empty title makes the daemon revert to the branch or directory name, which Kaji owns again.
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

	cmd.AddCommand(lsCmd, createCmd, renameCmd)
	// archive, setup, recovery and restore come from the workspace lifecycle commands.
	addWorkspaceLifecycleCommands(cmd)
	cmd.AddCommand(newWorkspaceSnoozeCmd(), newWorkspaceMuteCmd(), newWorkspaceLabelCmd())
	cmd.AddCommand(newWorkspaceSetCmd(), newWorkspaceCurrentCmd(), newWorkspaceTitleCmd())
	cmd.AddCommand(newWorkspaceShipCmd(), newWorkspaceRestackCmd(), newWorkspaceRestacksCmd(), newWorkspaceRestackResolveCmd())
	cmd.AddCommand(newWorkspaceBaseCmd())
	addWorkspaceOrganizeCommands(cmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

// --- permit ---

type PendingPermission struct {
	ID          string `json:"id"`
	SessionID   string `json:"sessionId"`
	Tool        string `json:"tool"`
	Description string `json:"description"`
}

func collectPermissions(sessions []protocol.SessionSnapshot) []PendingPermission {
	var out []PendingPermission
	for _, a := range sessions {
		for _, p := range a.PendingPermissions {
			out = append(out, PendingPermission{
				ID:          p.ID,
				SessionID:   a.ID,
				Tool:        p.ToolName,
				Description: cmdutil.FirstNonEmpty(p.Description, p.Command, p.FilePath, p.Title),
			})
		}
	}
	return out
}

// permissionArg returns the permission ID of a permit command, "" when none was given. An empty one is refused, because without an ID every pending request is answered.
func permissionArg(args []string, all bool) (string, error) {
	switch {
	case len(args) < 2:
		return "", nil
	case all:
		return "", errors.New("pass either a permission ID or --all, not both")
	case strings.TrimSpace(args[1]) == "":
		return "", errors.New("the permission ID is empty")
	}
	return strings.TrimSpace(args[1]), nil
}

// selectPermissions picks the requests to answer: all of them, or the one matching reqID (exact or a unique prefix).
func selectPermissions(pending []protocol.SessionPermissionRequest, reqID string, all bool) ([]protocol.SessionPermissionRequest, error) {
	if all || reqID == "" {
		return pending, nil
	}
	var found []protocol.SessionPermissionRequest
	ids := make([]string, len(pending))
	for i, p := range pending {
		if p.ID == reqID {
			return []protocol.SessionPermissionRequest{p}, nil
		}
		if strings.HasPrefix(p.ID, reqID) {
			found = append(found, p)
		}
		ids[i] = p.ID
	}
	switch len(found) {
	case 0:
	case 1:
		return found, nil
	default:
		return nil, fmt.Errorf("permission request %q is ambiguous (available: %s)", reqID, strings.Join(ids, ", "))
	}
	return nil, fmt.Errorf("permission request not found: %s (available: %s)", reqID, strings.Join(ids, ", "))
}

type permitResult struct {
	RequestID string `json:"requestId"`
	SessionID string `json:"sessionId"`
	Tool      string `json:"tool"`
	Result    string `json:"result"`
}

func respondPermissions(sessionRef, reqID string, all bool, build func(last bool) protocol.PermissionResponseRequest, result string) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		a, err := cmdutil.ResolveSession(ctx, cl, sessionRef)
		if err != nil {
			return err
		}
		if len(a.PendingPermissions) == 0 {
			return fmt.Errorf("no pending permissions for session %s", a.ID)
		}
		targets, err := selectPermissions(a.PendingPermissions, reqID, all)
		if err != nil {
			return err
		}
		var results []permitResult
		for i, p := range targets {
			// Interrupting stops the turn and cancels every other pending request, so only the last response carries it.
			req := build(i == len(targets)-1)
			req.SessionID = a.ID
			req.PermissionID = p.ID
			if err := cl.ResolvePermission(ctx, req); err != nil {
				return fmt.Errorf("respond to %s: %w (use \"kaji permit ls%s\" to check whether it is still pending)", p.ID, err, cmdutil.OnArg())
			}
			results = append(results, permitResult{RequestID: p.ID, SessionID: a.ID, Tool: p.ToolName, Result: result})
		}
		cmdutil.PrintOutput(results, func() {
			rows := make([][]string, len(results))
			for i, r := range results {
				rows[i] = []string{r.RequestID, r.SessionID, r.Tool, r.Result}
			}
			cmdutil.PrintTable([]string{"REQUEST ID", "SESSION", "TOOL", "RESULT"}, rows)
		})
		return nil
	})
}

func printPermissionRules(rules []protocol.PermissionRule) {
	if rules == nil {
		rules = []protocol.PermissionRule{}
	}
	cmdutil.PrintOutput(rules, func() {
		if len(rules) == 0 {
			fmt.Println("Nothing is allowed for the rest of the session.")
			return
		}
		rows := make([][]string, len(rules))
		for i, r := range rules {
			covers := "with any arguments"
			switch {
			case r.Command == "":
				covers = "whatever it runs"
			case r.Exact:
				covers = "exactly this command"
			}
			rows[i] = []string{r.ID, cmdutil.OneLine(cmp.Or(r.Command, r.Tool), 60), covers}
		}
		cmdutil.PrintTable([]string{"RULE", "ALLOWED", "COVERS"}, rows)
	})
}

func NewPermitCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "permit", Short: "Manage pending session permission requests"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List all pending permissions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				sessions, err := cl.ListSessions(ctx, "", true)
				if err != nil {
					return err
				}
				items := collectPermissions(sessions)
				cmdutil.PrintOutput(items, func() {
					if len(items) == 0 {
						fmt.Println("No pending permissions.")
						return
					}
					rows := make([][]string, len(items))
					for i, p := range items {
						rows[i] = []string{p.SessionID, p.ID, p.Tool, cmdutil.OneLine(cmdutil.OrDash(p.Description), 60)}
					}
					cmdutil.PrintTable([]string{"SESSION", "REQ_ID", "TOOL", "DESCRIPTION"}, rows)
				})
				return nil
			})
		},
	}

	var allowAll, always bool
	var input, scope string
	allowCmd := &cobra.Command{
		Use:   "allow <session-id> [permission-id]",
		Short: "Allow a pending permission (all pending ones when no ID is given)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var updated map[string]any
			if input != "" {
				if err := json.Unmarshal([]byte(input), &updated); err != nil {
					return fmt.Errorf("invalid JSON for --input: %w", err)
				}
			}
			reqID, err := permissionArg(args, allowAll)
			if err != nil {
				return err
			}
			switch {
			case scope != protocol.PermissionScopeTool && scope != protocol.PermissionScopeCommand:
				return fmt.Errorf("invalid --scope %q (use %s or %s)", scope, protocol.PermissionScopeTool, protocol.PermissionScopeCommand)
			case cmd.Flags().Changed("scope") && !always:
				return errors.New("--scope needs --always")
			}
			answer := protocol.PermissionResponseRequest{Decision: protocol.PermissionAllowOnce, UpdatedInput: updated}
			if always {
				answer.Decision, answer.Scope = protocol.PermissionAllowAlways, scope
			}
			return respondPermissions(args[0], reqID, allowAll, func(bool) protocol.PermissionResponseRequest {
				return answer
			}, "allowed")
		},
	}
	allowCmd.Flags().BoolVar(&allowAll, "all", false, "Allow all pending permissions for this session")
	allowCmd.Flags().StringVar(&input, "input", "", "Modified tool input parameters (JSON object)")
	allowCmd.Flags().BoolVar(&always, "always", false, "Do not ask again for the rest of the session (see --scope)")
	allowCmd.Flags().StringVar(&scope, "scope", protocol.PermissionScopeTool, "What --always covers: tool (whatever the tool runs) or command (what this shell command does, e.g. \"go test\")")

	var denyAll, interrupt bool
	var message string
	denyCmd := &cobra.Command{
		Use:   "deny <session-id> [permission-id]",
		Short: "Deny a pending permission",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) < 2 && !denyAll {
				return errors.New("permission ID is required unless --all is specified")
			}
			reqID, err := permissionArg(args, denyAll)
			if err != nil {
				return err
			}
			return respondPermissions(args[0], reqID, denyAll, func(last bool) protocol.PermissionResponseRequest {
				return protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny, Message: message, Interrupt: interrupt && last}
			}, "denied")
		},
	}
	denyCmd.Flags().BoolVar(&denyAll, "all", false, "Deny all pending permissions for this session")
	denyCmd.Flags().StringVar(&message, "message", "", "Denial reason passed to the session")
	denyCmd.Flags().BoolVar(&interrupt, "interrupt", false, "Stop the session after denial")

	rulesCmd := &cobra.Command{
		Use:   "rules <session-id>",
		Short: "List what is allowed for the rest of a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				printPermissionRules(a.PermissionRules)
				return nil
			})
		},
	}

	var revokeAll bool
	revokeCmd := &cobra.Command{
		Use:   "revoke <session-id> [rule-id]",
		Short: "Ask again about something that was allowed for the rest of a session",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 2) == revokeAll {
				return errors.New("give either a rule ID (see \"kaji permit rules\") or --all")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				req := protocol.PermissionRuleRemoveRequest{SessionID: a.ID}
				if len(args) == 2 {
					req.RuleID = args[1]
				}
				if a, err = cl.RemovePermissionRule(ctx, req); err != nil {
					return err
				}
				printPermissionRules(a.PermissionRules)
				return nil
			})
		},
	}
	revokeCmd.Flags().BoolVar(&revokeAll, "all", false, "Take back everything that was allowed")

	cmd.AddCommand(lsCmd, allowCmd, denyCmd, rulesCmd, revokeCmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}
