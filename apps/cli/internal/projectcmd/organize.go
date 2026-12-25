//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func addWorkspaceOrganizeCommands(cmd *cobra.Command) {
	cmd.AddCommand(newWorkspacePinCmd(), newWorkspaceColorCmd(), newWorkspaceMarkCmd(true), newWorkspaceMarkCmd(false), newWorkspaceEnvCmd())
}

// printWorkspaceMarks adds to `workspace current` how the user sorts and silences the workspace, one line for each mark it carries.
func printWorkspaceMarks(w protocol.Workspace, labels []protocol.WorkspaceLabel) {
	if w.Pinned {
		fmt.Println("pinned:     yes")
	}
	if w.Color != "" {
		fmt.Printf("color:      %s\n", w.Color)
	}
	var names []string
	for _, l := range labels {
		if slices.Contains(w.LabelIDs, l.ID) {
			names = append(names, l.Name)
		}
	}
	if len(names) > 0 {
		fmt.Printf("labels:     %s\n", strings.Join(names, ", "))
	}
	now := time.Now()
	if w.IsMuted(now) {
		fmt.Printf("mute:       %s\n", cmdutil.DescribeMute(w.Muted, w.MutedUntil))
	}
	if w.IsSnoozed(now) {
		until := "until woken"
		if !protocol.IsSnoozeIndefinite(w.SnoozedUntil) {
			until = "until " + w.SnoozedUntil.Local().Format("2006-01-02 15:04")
		}
		fmt.Printf("snoozed:    %s\n", until)
	}
	if w.SetupBlocked {
		fmt.Printf("setup:      waits for approval (kaji workspace setup %s)\n", w.ID)
	}
	if w.UntrustedSource != nil {
		fmt.Println("trust:      checked out from a fork; setup and scripts are blocked")
	}
}

func newWorkspacePinCmd() *cobra.Command {
	var off bool
	cmd := &cobra.Command{
		Use:   "pin <workspace-id>",
		Short: "Pin a workspace to the top of the list, or unpin it (--off)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if _, err := cmdutil.FindWorkspace(ctx, cl, args[0]); err != nil {
					return err
				}
				ws, err := cl.PinWorkspace(ctx, args[0], !off)
				if err != nil {
					return err
				}
				state := "pinned"
				if !ws.Pinned {
					state = "not pinned"
				}
				cmdutil.PrintOutput(ws, func() { fmt.Printf("%-12s %s\n", ws.ID, state) })
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&off, "off", false, "Unpin")
	return cmd
}

func newWorkspaceColorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "color <workspace-id> <color|none>",
		Short: "Tint a workspace: " + strings.Join(protocol.ColorTokens, ", ") + ", or none for its project's color",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			color, err := colorToken(args[1])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cl.SetWorkspaceColor(ctx, protocol.WorkspaceColorRequest{WorkspaceID: args[0], Color: color})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(ws, func() { fmt.Printf("%-12s %s\n", ws.ID, cmdutil.FirstNonEmpty(ws.Color, "none")) })
				return nil
			})
		},
	}
}

func newWorkspaceMarkCmd(unread bool) *cobra.Command {
	if unread {
		return &cobra.Command{
			Use:   "mark-unread <workspace-id>",
			Short: "Mark a workspace's latest finished agent as unread, to come back to it",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					id, err := cl.MarkWorkspaceUnread(ctx, args[0])
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(protocol.WorkspaceMarkUnreadResponse{WorkspaceID: args[0], MarkedAgentID: id}, func() {
						fmt.Printf("%-12s unread (%s)\n", args[0], id)
					})
					return nil
				})
			},
		}
	}
	return &cobra.Command{
		Use:   "mark-read <workspace-id>",
		Short: "Mark the finishes and errors of a workspace's agents and terminals as read",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ids, err := cl.ClearWorkspaceAttention(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(protocol.WorkspaceClearAttentionResponse{WorkspaceID: args[0], ClearedAgentIDs: ids}, func() {
					fmt.Printf("%-12s read (%d agent(s) cleared)\n", args[0], len(ids))
				})
				return nil
			})
		},
	}
}

// --- environment ---

func newWorkspaceEnvCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Show and change the environment variables of a workspace's agents, terminals and scripts",
		Long:  "A workspace's processes get the variables of its .env file, then the ones set here, then its secrets (kaji secret). Set and unset keep the variables in Kaji and leave .env alone unless you pass --dotenv.",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "ls <workspace-id>",
			Short: "Show the variables from .env and Kaji with their values, and the names of the secrets",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					env, err := cl.GetWorkspaceEnv(ctx, args[0])
					if err != nil {
						return err
					}
					printWorkspaceEnv(env)
					return nil
				})
			},
		},
		newWorkspaceEnvEditCmd("set <workspace-id> <NAME=value...>", "Set variables, keeping the others", func(env map[string]string, args []string) error {
			for _, a := range args {
				name, value, ok := strings.Cut(a, "=")
				if name = strings.TrimSpace(name); !ok || name == "" {
					return fmt.Errorf("%q is not NAME=value", a)
				}
				env[name] = value
			}
			return nil
		}),
		newWorkspaceEnvEditCmd("unset <workspace-id> <NAME...>", "Remove variables", func(env map[string]string, args []string) error {
			for _, name := range args {
				if _, ok := env[name]; !ok {
					return fmt.Errorf("%s is not set in Kaji for this workspace; to remove it from .env pass --dotenv", name)
				}
				delete(env, name)
			}
			return nil
		}),
	)
	return cmd
}

func newWorkspaceEnvEditCmd(use, short string, edit func(env map[string]string, args []string) error) *cobra.Command {
	var dotenv bool
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cmdutil.FindWorkspace(ctx, cl, args[0])
				if err != nil {
					return err
				}
				env := maps.Clone(ws.Env)
				if dotenv {
					// Writing .env replaces the file, so it starts from the variables already in it.
					cur, err := cl.GetWorkspaceEnv(ctx, ws.ID)
					if err != nil {
						return err
					}
					env = cur.Env
				}
				if env == nil {
					env = map[string]string{}
				}
				if err := edit(env, args[1:]); err != nil {
					return err
				}
				if _, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: ws.ID, Env: env, SyncDotEnv: dotenv}); err != nil {
					return err
				}
				saved, err := cl.GetWorkspaceEnv(ctx, ws.ID)
				if err != nil {
					return err
				}
				printWorkspaceEnv(saved)
				for _, name := range slices.Sorted(maps.Keys(ws.Env)) {
					_, kept := env[name]
					if _, inFile := saved.Env[name]; !kept && inFile {
						fmt.Fprintf(os.Stderr, "%s is still set by .env; pass --dotenv to remove it there too\n", name)
					}
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&dotenv, "dotenv", false, "Also rewrite the workspace's .env file with every variable; its comments are lost")
	return cmd
}

func printWorkspaceEnv(env protocol.WorkspaceEnvResponse) {
	cmdutil.PrintOutput(env, func() {
		for _, name := range slices.Sorted(maps.Keys(env.Env)) {
			fmt.Printf("%s=%s\n", name, env.Env[name])
		}
		for _, s := range env.Secrets {
			fmt.Printf("%s (secret)\n", s.Name)
		}
	})
}

// --- labels ---

func findLabel(ctx context.Context, cl *client.Client, name string) (protocol.WorkspaceLabel, []protocol.WorkspaceLabel, error) {
	list, err := cl.ListLabels(ctx)
	if err != nil {
		return protocol.WorkspaceLabel{}, nil, err
	}
	var matches []protocol.WorkspaceLabel
	for _, l := range list {
		if l.ID == name {
			return l, list, nil
		}
		if strings.EqualFold(l.Name, strings.TrimSpace(name)) {
			matches = append(matches, l)
		}
	}
	switch len(matches) {
	case 0:
		return protocol.WorkspaceLabel{}, nil, fmt.Errorf("label not found: %s", name)
	case 1:
		return matches[0], list, nil
	}
	return protocol.WorkspaceLabel{}, nil, fmt.Errorf("%d labels are called %q; name one by its ID from kaji workspace label ls", len(matches), name)
}

func newLabelListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List the labels and how many workspaces carry each",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListLabels(ctx)
				if err != nil {
					return err
				}
				workspaces, err := cl.ListWorkspaces(ctx, false)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, l := range list {
						n := 0
						for _, w := range workspaces {
							if slices.Contains(w.LabelIDs, l.ID) {
								n++
							}
						}
						rows[i] = []string{l.ID, l.Name, cmdutil.OrDash(l.Color), fmt.Sprint(n)}
					}
					cmdutil.PrintTable([]string{"LABEL ID", "NAME", "COLOR", "WORKSPACES"}, rows)
				})
				return nil
			})
		},
	}
}

func newLabelUpdateCmd() *cobra.Command {
	var name, color string
	cmd := &cobra.Command{
		Use:   "update <label>",
		Short: "Rename or recolor a label on every workspace that carries it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("name") && !cmd.Flags().Changed("color") {
				return errors.New("pass --name, --color or both")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				l, all, err := findLabel(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if cmd.Flags().Changed("name") {
					if l.Name, err = protocol.NormalizeLabelName(name); err != nil {
						return err
					}
					if slices.ContainsFunc(all, func(o protocol.WorkspaceLabel) bool { return o.ID != l.ID && strings.EqualFold(o.Name, l.Name) }) {
						return fmt.Errorf("another label is already called %q", l.Name)
					}
				}
				if cmd.Flags().Changed("color") {
					if !protocol.ValidColorToken(color) {
						return fmt.Errorf("unknown color %q (one of %s)", color, strings.Join(protocol.ColorTokens, ", "))
					}
					l.Color = color
				}
				saved, err := cl.SaveLabel(ctx, l)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Printf("%-12s %s (%s)\n", saved.ID, saved.Name, saved.Color) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "New name; trimmed and lowercased")
	cmd.Flags().StringVar(&color, "color", "", "New color: "+strings.Join(protocol.ColorTokens, ", "))
	return cmd
}

func newLabelDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <label>",
		Short: "Delete a label and take it off every workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				l, _, err := findLabel(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if err := cl.DeleteLabel(ctx, l.ID); err != nil {
					return err
				}
				cmdutil.PrintDone("deleted", l.ID, "Deleted label "+l.Name)
				return nil
			})
		},
	}
}

// --- archiving ---

// printArchiveRisk lists the git-ignored files only this worktree has, which `workspace archive --remove-worktree` would delete.
func printArchiveRisk(ctx context.Context, cl *client.Client, workspaceID string) error {
	res, err := cl.InspectWorkspaceArchive(ctx, workspaceID)
	if err != nil {
		return err
	}
	cmdutil.PrintOutput(res, func() {
		files := res.LocalFiles
		if !files.Risky() {
			fmt.Printf("%-12s no git-ignored files at risk\n", res.WorkspaceID)
			return
		}
		if files.Total > 0 {
			fmt.Printf("%-12s %d git-ignored file(s) at risk\n", res.WorkspaceID, files.Total)
		}
		for _, f := range files.Unsaved {
			fmt.Println("  " + f)
		}
		if files.Unknown {
			fmt.Println("The check was cut short, so more files may be at risk.")
		}
	})
	return nil
}

func newCleanupDeleteBranchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete-branch <workspace-id> <branch>",
		Short: "Force-delete the branch a cleanup kept because git did not consider it merged",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.DeleteKeptBranches(ctx, []protocol.WorkspaceCleanupBranchRef{{WorkspaceID: args[0], Branch: args[1]}})
				if err != nil {
					return err
				}
				for _, r := range res.Results {
					if !r.Deleted {
						return fmt.Errorf("%s: branch %s: %s", r.WorkspaceID, r.Branch, r.Error)
					}
				}
				cmdutil.PrintOutput(res, func() { fmt.Printf("%-12s deleted branch %s\n", args[0], args[1]) })
				return nil
			})
		},
	}
}
