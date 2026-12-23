//go:build !js

package projectcmd

import (
	"context"
	"fmt"
	"os"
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
			cl, dialErr := cmdutil.DialClient(ctx, client.EventHandlers{})
			if dialErr == nil {
				defer cl.Close()
				// The daemon may run on another computer, so it decides whether the directory exists. Creating the workspace alone does not check that.
				if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: abs}); err != nil {
					return err
				}
				if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: abs}); err != nil {
					return err
				}
			} else if st, err := os.Stat(abs); err != nil {
				return err
			} else if !st.IsDir() {
				return fmt.Errorf("%s is not a directory", abs)
			}
			if runtime.GOOS == "darwin" {
				if err := exec.Command("open", "-a", "Kaji", abs).Run(); err == nil {
					cmdutil.PrintDone("opened", abs, "Opened "+abs+" in Kaji")
					return nil
				}
			}
			if dialErr != nil {
				return dialErr
			}
			cmdutil.PrintDone("registered", abs, "Workspace ready: "+abs)
			return nil
		},
	}
}
