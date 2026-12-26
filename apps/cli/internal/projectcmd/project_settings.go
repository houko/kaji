//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func addProjectSettingsCommands(project *cobra.Command) {
	project.AddCommand(newProjectShowCmd(), newProjectUpdateCmd(), newProjectSetupCmd(), newProjectDirsCmd())
}

func printProjectSettings(p protocol.Project) {
	cmdutil.PrintOutput(p, func() {
		shared := strings.Join(p.SharedPaths, ", ")
		ship := string(p.ShipMode)
		if p.ShipPrompt != "" {
			ship += " (prompt " + p.ShipPrompt + ")"
		}
		cleanup := protocol.ProjectCleanupInherit
		if p.Cleanup != nil {
			cleanup = p.Cleanup.Mode
		}
		fmt.Printf("project:         %s  %s\n", p.ID, p.Name)
		fmt.Printf("path:            %s\n", p.Path)
		fmt.Printf("remote:          %s\n", cmdutil.OrDash(p.RemoteURL))
		fmt.Printf("default branch:  %s\n", cmdutil.OrDash(p.DefaultBranch))
		fmt.Printf("worktree setup:  %s\n", cmdutil.OrDash(p.WorktreeSetup))
		fmt.Printf("shared paths:    %s\n", cmdutil.OrDash(shared))
		fmt.Printf("ship:            %s\n", cmdutil.FirstNonEmpty(ship, string(protocol.ShipBranchPR)))
		fmt.Printf("cleanup:         %s\n", cleanup)
		fmt.Printf("color:           %s\n", cmdutil.OrDash(p.IconColor))
	})
}

func newProjectShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <project-id>",
		Short: "Show a project's settings",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := findProject(ctx, cl, args[0])
				if err != nil {
					return err
				}
				printProjectSettings(p)
				return nil
			})
		},
	}
}

func newProjectSetupCmd() *cobra.Command {
	var use bool
	cmd := &cobra.Command{
		Use:   "suggest-setup <project-id>",
		Short: "Show the command that installs a project's dependencies in its new worktrees",
		Long:  "Show the command that installs a project's dependencies in its new worktrees, judged by its lockfiles. Nothing runs; --use saves it as the project's setup command, which then runs in every new worktree.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := findProject(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if !cl.ServerInfo().Features.ProjectSetupSuggest {
					return errors.New("this daemon is too old to suggest a setup command")
				}
				command, err := cl.SuggestProjectSetup(ctx, p.ID)
				if err != nil {
					return err
				}
				if use {
					if command == "" {
						return errors.New("there is no setup command to suggest for this project")
					}
					p.WorktreeSetup = command
					saved, err := cl.UpdateProject(ctx, p)
					if err != nil {
						return err
					}
					printProjectSettings(saved.Project)
					return nil
				}
				cmdutil.PrintOutput(protocol.ProjectSetupSuggestResponse{Command: command}, func() { fmt.Println(cmdutil.OrDash(command)) })
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&use, "use", false, "Save it as the project's setup command")
	return cmd
}

func newProjectUpdateCmd() *cobra.Command {
	var setup, shipMode, shipPrompt, color, cleanup string
	var shared []string
	cmd := &cobra.Command{
		Use:   "update <project-id>",
		Short: "Change a project's settings; an empty value clears one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var edits []func(*protocol.Project)
			if f.Changed("setup") {
				edits = append(edits, func(p *protocol.Project) { p.WorktreeSetup = strings.TrimSpace(setup) })
			}
			if f.Changed("shared-path") {
				var paths []string
				for _, s := range shared {
					if s = strings.TrimSpace(s); s != "" {
						paths = append(paths, s)
					}
				}
				edits = append(edits, func(p *protocol.Project) { p.SharedPaths = paths })
			}
			if f.Changed("ship-mode") {
				mode := protocol.ShipMode(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(shipMode)), "-", "_"))
				if mode != "" && !mode.Valid() {
					return fmt.Errorf("--ship-mode must be branch_pr, trunk or custom, not %q", shipMode)
				}
				edits = append(edits, func(p *protocol.Project) {
					p.ShipMode = mode
					if mode != protocol.ShipCustom {
						p.ShipPrompt = ""
					}
				})
			}
			if f.Changed("ship-prompt") {
				edits = append(edits, func(p *protocol.Project) { p.ShipPrompt = strings.TrimSpace(shipPrompt) })
			}
			if f.Changed("color") {
				token, err := colorToken(color)
				if err != nil {
					return err
				}
				edits = append(edits, func(p *protocol.Project) { p.IconColor = token })
			}
			if f.Changed("cleanup") {
				var override *protocol.ProjectWorkspaceCleanup
				switch mode := protocol.ProjectCleanupMode(cleanup); mode {
				case protocol.ProjectCleanupInherit, "":
				case protocol.ProjectCleanupOff:
					override = &protocol.ProjectWorkspaceCleanup{Mode: mode}
				default:
					return fmt.Errorf("--cleanup must be inherit or off, not %q", cleanup)
				}
				edits = append(edits, func(p *protocol.Project) { p.Cleanup = override })
			}
			if len(edits) == 0 {
				return errors.New("pass at least one setting to change")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := findProject(ctx, cl, args[0])
				if err != nil {
					return err
				}
				for _, edit := range edits {
					edit(&p)
				}
				saved, err := cl.UpdateProject(ctx, p)
				if err != nil {
					return err
				}
				printProjectSettings(saved.Project)
				if f.Changed("shared-path") {
					for _, skip := range saved.UnlinkedPaths {
						why := "is no folder of " + saved.Path + " now"
						switch skip.Reason {
						case protocol.SharedDirSkipNotIgnored:
							why = "is not ignored by git"
						case protocol.SharedDirSkipFailed:
							why = "could not be checked with git"
						}
						fmt.Fprintf(os.Stderr, "%s %s, so new worktrees get no link to it.\n", skip.Path, why)
					}
				}
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&setup, "setup", "", "Command to run in every new worktree")
	f.StringArrayVar(&shared, "shared-path", nil, "Git-ignored folder, relative to the main checkout, to link from it into new worktrees, replacing the current list (repeatable)")
	f.StringVar(&shipMode, "ship-mode", "", "How Ship delivers when kaji.yaml does not say: branch_pr, trunk or custom")
	f.StringVar(&shipPrompt, "ship-prompt", "", "Saved prompt a custom ship mode runs")
	f.StringVar(&color, "color", "", "Color of the project: "+strings.Join(protocol.ColorTokens, ", "))
	f.StringVar(&cleanup, "cleanup", "", "Workspace cleanup: inherit the daemon's rules, or off for this project")
	return cmd
}

// colorToken checks a palette color; "" and "none" clear it.
func colorToken(value string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(value))
	if c == "" || c == "none" {
		return "", nil
	}
	if !slices.Contains(protocol.ColorTokens, c) {
		return "", fmt.Errorf("unknown color %q (one of %s, or none)", value, strings.Join(protocol.ColorTokens, ", "))
	}
	return c, nil
}

func newProjectDirsCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "dirs [query]",
		Short: "Find folders on the host to add as a project",
		Long:  "List the folders of the host's home directory whose name contains the query. A query that starts with / or ~ lists the folders of that path instead.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := ""
			if len(args) == 1 {
				query = args[0]
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.SuggestDirectories(ctx, "", query, limit)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					for _, d := range list {
						kind := "folder"
						if d.IsGit {
							kind = "git"
						}
						fmt.Printf("%-7s %s\n", kind, d.Path)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "Maximum results (up to 50)")
	return cmd
}
