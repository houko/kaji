//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newCheckoutRepositoriesCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:     "repositories",
		Aliases: []string{"repos"},
		Short:   "List the git repositories below a folder that is none itself, with their branches and changes",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.FolderRepositories(ctx, protocol.FolderRepositoriesRequest{Cwd: *cwd, Fresh: true})
				if protocol.IsUnsupportedRPCError(err) {
					return errors.New("the daemon runs an older Kaji that cannot list repositories; update it")
				}
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					if len(res.Repositories) == 0 {
						fmt.Printf("No repositories below %s\n", *cwd)
					} else {
						cmdutil.PrintTable([]string{"PATH", "BRANCH", "CHANGED", "AHEAD", "BEHIND"}, repositoryRows(res.Repositories))
					}
					if res.Incomplete {
						fmt.Fprintln(os.Stderr, "The folder is large: it may hold more repositories than these")
					}
				})
				return nil
			})
		},
	}
}

func repositoryRows(repositories []protocol.FolderRepository) [][]string {
	rows := make([][]string, len(repositories))
	for i, r := range repositories {
		rows[i] = []string{r.Path, cmdutil.OrDash(r.Status.Branch), strconv.Itoa(r.Status.ChangedFiles), strconv.Itoa(r.Status.Ahead), strconv.Itoa(r.Status.Behind)}
	}
	return rows
}
