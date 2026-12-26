//go:build !js

package projectcmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/uicmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewOpenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open [path]",
		Short: "Open a directory in the Kaji desktop app or register a workspace",
		Long:  "Open a directory in the Kaji desktop app, registering it as a workspace if none has it. When --host, --home, --app or the environment chooses the daemon, only a running app that uses that daemon opens the directory.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			abs, err := cmdutil.WorkingDir(target)
			if err != nil {
				return err
			}
			// Try registering workspace on running daemon first.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, dialErr := cmdutil.DialClient(ctx, client.EventHandlers{})
			if dialErr == nil {
				defer cl.Close()
				// The daemon may run on another computer, so it decides whether the directory exists.
				list, err := cl.ListWorkspaces(ctx, false)
				if err != nil {
					return err
				}
				if !slices.ContainsFunc(list, func(w protocol.Workspace) bool { return filepath.Clean(w.Cwd) == filepath.Clean(abs) }) {
					if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: abs}); err != nil {
						return err
					}
				}
			} else if st, err := os.Stat(abs); err != nil {
				return err
			} else if !st.IsDir() {
				return fmt.Errorf("%s is not a directory", abs)
			}
			app := "Kaji"
			if cmdutil.DaemonChosen() {
				if dialErr != nil {
					return dialErr
				}
				app = uicmd.BundleFor(ctx, cl.ServerInfo().ServerID)
			}
			if runtime.GOOS == "darwin" && app != "" {
				if err := exec.Command("open", "-a", app, abs).Run(); err == nil {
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
