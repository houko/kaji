//go:build !js

package sessioncmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

func newSessionFilesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "files <session-id>",
		Short: "List the files a session wrote or edited, the last changed first, also outside a git repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				res, err := cl.SessionFiles(ctx, a.ID)
				if err != nil {
					return err
				}
				paths := make([]string, len(res.Files))
				for i, f := range res.Files {
					paths[i] = f.Path
				}
				cmdutil.PrintOutputIDs(res, paths, func() {
					if len(res.Files) == 0 {
						fmt.Println("This session has not changed any files.")
						return
					}
					for _, f := range res.Files {
						gone := ""
						if f.Deleted {
							gone = "  (deleted)"
						}
						fmt.Printf("%s  %s%s\n", f.Timestamp.Local().Format("2006-01-02 15:04"), f.Path, gone)
					}
					if res.Truncated {
						fmt.Printf("Only the %d files changed last are listed.\n", len(res.Files))
					}
				})
				return nil
			})
		},
	}
}
