//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// addProjectShellCommands adds the add-project helpers to `kaji project`: suggestions from provider history and creating a new project folder on the host.
func addProjectShellCommands(project *cobra.Command) {
	var providers []string
	var since string
	var limit int
	suggest := &cobra.Command{
		Use:   "suggest",
		Short: "List folders you already ran agents in that are not projects yet",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			resp, err := cl.ListProjectSuggestions(ctx, protocol.ProjectSuggestionsRequest{Providers: providers, Since: since, Limit: limit})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(resp, func() {
				for _, s := range resp.Suggestions {
					fmt.Printf("%-24s %3d sessions  %-16s %s\n", s.DisplayName, s.SessionCount, strings.Join(s.ProviderIDs, ","), s.RootPath)
				}
				for _, e := range resp.ProviderErrors {
					fmt.Printf("%s: %s\n", e.Provider, e.Message)
				}
			})
			return nil
		},
	}
	suggest.Flags().StringSliceVar(&providers, "provider", nil, "only scan these providers")
	suggest.Flags().StringVar(&since, "since", "", "RFC 3339 timestamp; defaults to 30 days ago")
	suggest.Flags().IntVar(&limit, "limit", 0, "maximum number of suggestions (default 20)")

	mkdir := &cobra.Command{
		Use:   "mkdir <parent-dir> <name>",
		Short: "Create a new folder on the host and add it as a project",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			parent, err := newFolderParent(args[0])
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			resp, err := cl.CreateProjectDirectory(ctx, parent, args[1])
			if err != nil {
				if resp.ErrorCode != "" {
					return fmt.Errorf("%s (%s)", err, resp.ErrorCode)
				}
				return err
			}
			cmdutil.PrintOutput(resp, func() {
				fmt.Printf("%-14s %s\n", resp.Project.ID, resp.DirectoryPath)
			})
			return nil
		},
	}
	project.AddCommand(suggest, mkdir)
}

// newFolderParent is the parent directory to send to the daemon. A relative one starts here, not where the daemon runs, while only the daemon knows whose home a quoted ~ stands for.
func newFolderParent(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("the parent directory is empty")
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		return dir, nil
	}
	return cmdutil.WorkingDir(dir)
}
