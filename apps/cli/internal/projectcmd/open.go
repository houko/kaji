//go:build !js

package projectcmd

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewOpenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open [path]",
		Short: "Open a directory in the Kaji desktop app or register a workspace",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := "."
			if len(args) == 1 {
				target = args[0]
			}
			abs, err := filepath.Abs(target)
			if err != nil {
				return err
			}
			// Try registering workspace on running daemon first.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if cl, err := cmdutil.DialClient(ctx, client.EventHandlers{}); err == nil {
				defer cl.Close()
				_, _ = cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: abs})
			}
			if runtime.GOOS == "darwin" {
				if err := exec.Command("open", "-a", "Kaji", abs).Start(); err == nil {
					fmt.Printf("Opened %s in Kaji\n", abs)
					return nil
				}
			}
			fmt.Printf("Workspace ready: %s\n", abs)
			return nil
		},
	}
}
