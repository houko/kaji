//go:build !js

package gitcmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewCloneCmd() *cobra.Command {
	var dir, proto string
	cmd := &cobra.Command{
		Use:   "clone <owner/repo|url>",
		Short: "Clone a GitHub repository and register it as a Kaji project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := ""
			if strings.TrimSpace(dir) != "" {
				var err error
				if target, err = cmdutil.HomeOrWorkingDir(dir); err != nil {
					return err
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), protocol.GitCloneTimeout+time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			path, proj, err := cl.CloneRepo(ctx, args[0], target, proto)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]any{"path": path, "project": proj}, func() {
				fmt.Printf("Cloned %s into %s\n", args[0], path)
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "Target directory path (default: a folder named after the repository in the host's home folder)")
	cmd.Flags().StringVar(&proto, "protocol", "https", "Clone protocol (https or ssh)")
	return cmd
}
