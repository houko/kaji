//go:build !js

package gitcmd

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewForgeCmd exposes the forge layer (GitHub, GitLab, Gitea, Forgejo, Codeberg) on the CLI.
func NewForgeCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "forge", Short: "Inspect pull/merge requests and issues on the repository's forge"}
	var cwd string
	cmd.PersistentFlags().StringVar(&cwd, "cwd", "", "Repository path (default: current directory)")
	cmdutil.AddOnFlag(cmd)

	withClient := func(timeout time.Duration, fn func(ctx context.Context, cl *client.Client, dir string) error) error {
		dir, err := cmdutil.WorkingDir(cwd)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
		if err != nil {
			return err
		}
		defer cl.Close()
		return fn(ctx, cl, dir)
	}

	infoCmd := &cobra.Command{
		Use:   "info",
		Short: "Show which forge hosts the origin remote",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(20*time.Second, func(ctx context.Context, cl *client.Client, dir string) error {
				info, err := cl.ForgeInfo(ctx, dir)
				if err != nil {
					return err
				}
				if info == nil {
					return fmt.Errorf("no supported forge found for %s", dir)
				}
				cmdutil.PrintOutput(info, func() {
					def := protocol.LookupForgeDefinition(info.ID)
					cli := "installed"
					if !info.CLIInstalled {
						cli = "missing (sign in with: " + def.SignInCommandFor(info.Host) + ")"
					} else if info.NeedsSignIn() {
						cli = "installed, not signed in (sign in with: " + def.SignInCommandFor(info.Host) + ")"
					}
					fmt.Printf("%s  %s\n%s CLI: %s\n", def.DisplayName, info.WebURL, def.CLI, cli)
				})
				return nil
			})
		},
	}

	var state string
	var issueLimit, searchLimit int
	prsCmd := &cobra.Command{
		Use:     "prs",
		Aliases: []string{"mrs"},
		Short:   "List pull/merge requests",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client, dir string) error {
				prs, err := cl.ListGitHubPRs(ctx, dir, state)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(prs, func() {
					for _, pr := range prs {
						def := protocol.LookupForgeDefinition(pr.Forge)
						fmt.Printf("%s%-5d %-8s %-28s %s\n", def.ChangeRequestPrefix, pr.Number, pr.State, pr.HeadBranch, pr.Title)
					}
				})
				return nil
			})
		},
	}
	prsCmd.Flags().StringVar(&state, "state", "open", "open | closed | merged | all")

	var tracker string
	issuesCmd := &cobra.Command{
		Use:   "issues",
		Short: "List the repository's issues, or Linear's or Jira's with --tracker",
		RunE: func(cmd *cobra.Command, args []string) error {
			if tracker != "" {
				return listTrackerIssues(tracker, state, issueLimit)
			}
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client, dir string) error {
				issues, err := cl.ListForgeIssues(ctx, dir, state, issueLimit)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(issues, func() {
					for _, is := range issues {
						fmt.Printf("#%-5d %-8s %s\n", is.Number, is.State, is.Title)
					}
				})
				return nil
			})
		},
	}
	issuesCmd.Flags().StringVar(&state, "state", "open", "open | closed | all")
	issuesCmd.Flags().StringVar(&tracker, "tracker", "", "linear or jira: list the issues of the account set in the daemon's environment instead (LINEAR_API_TOKEN, or JIRA_BASE_URL, JIRA_USER and JIRA_API_TOKEN)")
	issuesCmd.Flags().IntVar(&issueLimit, "limit", 30, "Maximum issues to list (up to 100)")

	searchCmd := &cobra.Command{
		Use:   "search [query]",
		Short: "Search open issues and pull/merge requests by title or number",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			q := ""
			if len(args) > 0 {
				q = args[0]
			}
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client, dir string) error {
				items, err := cl.SearchForgeItems(ctx, protocol.ForgeSearchRequest{Cwd: dir, Query: q, Limit: searchLimit})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(items, func() {
					for _, it := range items {
						fmt.Printf("%-22s %s\n", protocol.ForgeItemLabel(it.Forge, it.Kind, it.Number), it.Title)
					}
				})
				return nil
			})
		},
	}
	searchCmd.Flags().IntVar(&searchLimit, "limit", 20, "Maximum results (up to 50)")

	checksCmd := &cobra.Command{
		Use:   "checks [number]",
		Short: "Show CI checks for a pull/merge request (default: current branch)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := optionalNumber(args)
			if err != nil {
				return err
			}
			return withClient(40*time.Second, func(ctx context.Context, cl *client.Client, dir string) error {
				pr, err := cl.GetPRChecks(ctx, dir, n)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(pr, func() {
					fmt.Printf("%s: %s\n", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.Title)
					for _, c := range pr.Checks {
						result := c.Conclusion
						if result == "" {
							result = c.Status
						}
						fmt.Printf("  %-10s %s\n", result, c.Name)
					}
				})
				return nil
			})
		},
	}

	var method string
	mergeCmd := &cobra.Command{
		Use:   "merge <number>",
		Short: "Merge a pull/merge request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := optionalNumber(args)
			if err != nil {
				return err
			}
			return withClient(60*time.Second, func(ctx context.Context, cl *client.Client, dir string) error {
				if err := forgeReady(ctx, cl, dir); err != nil {
					return err
				}
				if err := cl.MergeChangeRequest(ctx, dir, n, method); err != nil {
					return err
				}
				cmdutil.PrintDone("merged", "", fmt.Sprintf("Merged #%d", n))
				return nil
			})
		},
	}
	mergeCmd.Flags().StringVar(&method, "method", "squash", "merge | squash | rebase")

	var disable bool
	autoMergeCmd := &cobra.Command{
		Use:   "auto-merge <number>",
		Short: "Enable (or --disable) auto-merge on a pull/merge request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := optionalNumber(args)
			if err != nil {
				return err
			}
			return withClient(60*time.Second, func(ctx context.Context, cl *client.Client, dir string) error {
				if err := forgeReady(ctx, cl, dir); err != nil {
					return err
				}
				if err := cl.SetChangeRequestAutoMerge(ctx, protocol.ForgeAutoMergeRequest{Cwd: dir, Number: n, Method: method, Enabled: !disable}); err != nil {
					return err
				}
				printAutoMerge(!disable)
				return nil
			})
		},
	}
	autoMergeCmd.Flags().StringVar(&method, "method", "squash", "merge | squash | rebase")
	autoMergeCmd.Flags().BoolVar(&disable, "disable", false, "Disable auto-merge instead of enabling it")

	cmd.AddCommand(infoCmd, prsCmd, issuesCmd, searchCmd, checksCmd, mergeCmd, autoMergeCmd)
	cmd.AddCommand(newForgeShowCmd(&cwd), newForgeAccountsCmd(), newForgeReposCmd())
	return cmd
}

func optionalNumber(args []string) (int, error) {
	if len(args) == 0 {
		return 0, nil
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid number %q", args[0])
	}
	return n, nil
}
