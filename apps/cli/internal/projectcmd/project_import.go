//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// cloneTimeout allows for the longest clone the daemon does.
const cloneTimeout = protocol.GitCloneTimeout + time.Minute

func addProjectImportCommands(cmd *cobra.Command) {
	cmd.AddCommand(newImportCmd(), newSyncCmd(), newReposCmd(), newGitHubCmd())
}

func newImportCmd() *cobra.Command {
	var proto string
	cmd := &cobra.Command{
		Use:   "import <owner/repo|url>",
		Short: "Clone a repository into a folder the daemon chooses and register it as a project",
		Long: `Clone a repository into a folder the daemon chooses and register it as a project.

It goes to <root>/<host>/<owner>/<repo>, where root is projects in the Kaji home unless projects.root in config.yaml names another folder. A repository that is a project already is not cloned again. The clone uses the access git and gh have on the daemon's computer, and the daemon's GitHub sign-in (kaji project github login) where that is refused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if proto != "https" && proto != "ssh" {
				return fmt.Errorf("--protocol is https or ssh, not %q", proto)
			}
			return cmdutil.WithClient(cloneTimeout, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: args[0], Protocol: proto})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() { fmt.Println(importLine(resp, "")) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&proto, "protocol", "https", "How to reach owner/repo: https or ssh")
	return cmd
}

func importLine(resp protocol.ProjectImportResponse, on string) string {
	what := "Imported"
	if resp.Existing {
		what = "Already there:"
	}
	return fmt.Sprintf("%s %s (%s) in %s%s", what, resp.Project.Name, resp.Project.ID, resp.Project.Path, on)
}

func newSyncCmd() *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use:   "sync <project-id> --to <host>",
		Short: "Clone a project's repository on a connected host, so sessions can be placed there",
		Long: `Clone a project's repository on a connected host, so sessions can be placed there.

The host clones from the project's origin with its own access, and gets no sign-in from this one. Only what was pushed arrives. For a private GitHub repository sign the host in first: kaji project github login --on <host>.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cloneTimeout, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.SyncProject(ctx, protocol.ProjectSyncRequest{ProjectID: args[0], HostID: to})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() { fmt.Println(importLine(resp.ProjectImportResponse, " on "+resp.Host.Name)) })
				return nil
			})
		},
	}
	cmdutil.NamedVar(cmd.Flags(), &to, "to", "Connected host (ID or name, see kaji host ls)")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func newReposCmd() *cobra.Command {
	var limit int
	var refresh bool
	cmd := &cobra.Command{
		Use:   "repos [words]",
		Short: "List or search the GitHub repositories you can import",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.GitHubRepos(ctx, protocol.GitHubRepoListRequest{Query: strings.Join(args, " "), Limit: limit, Refresh: refresh})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp.Repos, func() {
					rows := make([][]string, len(resp.Repos))
					for i, r := range resp.Repos {
						access := "public"
						if r.Private {
							access = "private"
						}
						rows[i] = []string{r.FullName, access, cmdutil.OrDash(r.Description)}
					}
					cmdutil.PrintTable([]string{"REPOSITORY", "ACCESS", "DESCRIPTION"}, rows)
				})
				if n := resp.Total - len(resp.Repos); n > 0 {
					fmt.Fprintf(os.Stderr, "%d more: search for a word, or raise --limit\n", n)
				}
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 50, "How many repositories to list")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Ask GitHub again, not the list of the last minute")
	return cmd
}

func newGitHubCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "github",
		Short: "Sign the daemon in to GitHub to import private repositories",
	}
	var clientID string
	login := &cobra.Command{
		Use:   "login",
		Short: "Sign in with a code that you enter on GitHub, on any device",
		Long: `Sign in with a code that you enter on GitHub, on any device.

The daemon keeps the token among its sealed secrets and uses it for its own git commands. Sessions do not get it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(20*time.Minute, func(ctx context.Context, cl *client.Client) error {
				ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
				defer stop()
				code, err := cl.GitHubConnectStart(ctx, strings.TrimSpace(clientID))
				if err != nil {
					return err
				}
				// On stderr, so that the output is only the result.
				fmt.Fprintf(os.Stderr, "Open %s and enter the code %s\nWaiting until %s ...\n", code.VerificationURL, code.UserCode, code.ExpiresAt.Local().Format("15:04"))
				st, err := waitForGitHub(ctx, cl, code)
				if err != nil {
					return err
				}
				printGitHubStatus(st)
				return nil
			})
		},
	}
	login.Flags().StringVar(&clientID, "client-id", "", "OAuth app to sign in with, kept for the next time (default: the one Kaji was built with)")

	status := &cobra.Command{
		Use:   "status",
		Short: "Show whether the daemon is signed in to GitHub",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.GitHubStatus(ctx)
				if err != nil {
					return err
				}
				printGitHubStatus(st)
				return nil
			})
		},
	}

	logout := &cobra.Command{
		Use:   "logout",
		Short: "Delete the daemon's GitHub token",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.GitHubStatus(ctx)
				if err != nil {
					return err
				}
				if err := cl.GitHubDisconnect(ctx); err != nil {
					return err
				}
				line := "The daemon is signed out of GitHub."
				if st.AccessURL != "" {
					line += " To take the app's access back as well, open " + st.AccessURL
				}
				cmdutil.PrintDone("github-logout", "", line)
				return nil
			})
		},
	}
	cmd.AddCommand(login, status, logout)
	return cmd
}

// waitForGitHub polls until the sign-in that code belongs to is over. An interrupt cancels it.
func waitForGitHub(ctx context.Context, cl *client.Client, code protocol.GitHubDeviceCode) (protocol.GitHubStatus, error) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = cl.GitHubConnectCancel(cctx)
			return protocol.GitHubStatus{}, errors.New("the sign-in was cancelled")
		case <-tick.C:
		}
		st, err := cl.GitHubStatus(ctx)
		switch {
		case ctx.Err() != nil:
			continue
		case err != nil:
			return st, err
		case st.Pending != nil && st.Pending.UserCode != code.UserCode:
			return st, errors.New("another sign-in took the place of this one")
		case st.Pending != nil:
			continue
		case st.Error != "":
			return st, errors.New(st.Error)
		case !st.Connected:
			return st, errors.New("the sign-in was cancelled")
		}
		return st, nil
	}
}

func printGitHubStatus(st protocol.GitHubStatus) {
	cmdutil.PrintOutput(st, func() {
		switch {
		case st.Connected:
			fmt.Printf("Signed in to GitHub as %s\n", st.Login)
		case st.Pending != nil:
			fmt.Printf("Waiting for the code %s at %s\n", st.Pending.UserCode, st.Pending.VerificationURL)
		case st.ClientID == "":
			fmt.Println("Not signed in to GitHub, and no OAuth app is set: see kaji project github login --help")
		default:
			fmt.Println("Not signed in to GitHub")
		}
		if st.Error != "" && !st.Connected {
			fmt.Println(st.Error)
		}
	})
}
