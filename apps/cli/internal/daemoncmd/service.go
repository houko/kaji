//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/service"
)

// newDaemonServiceCmd manages the launchd/systemd user service that keeps the daemon running after login or boot (Cindy apps/host plist and systemd unit).
func newDaemonServiceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "service", Short: "Run the daemon as a launchd (macOS) or systemd (Linux) user service"}

	var listen string
	install := &cobra.Command{
		Use:   "install",
		Short: "Install and start the user service, taking over from a running daemon (its terminals keep running)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmdutil.FlagHost != "" {
				return errors.New("the service runs the local daemon; --host does not apply")
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			st, err := installDaemonService(cmdutil.FlagHome, exe, listen)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() {
				fmt.Printf("Installed %s service: %s\n", st.Manager, st.Path)
				if runtime.GOOS == "linux" {
					fmt.Println(service.LingerHint)
				}
			})
			return nil
		},
	}
	install.Flags().StringVar(&listen, "listen", "", "Listen address (default from config.yaml, 127.0.0.1:6767)")

	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the user service and remove it",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := service.Uninstall()
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() { fmt.Println("Removed the daemon service.") })
			return nil
		},
	}

	status := &cobra.Command{
		Use:   "status",
		Short: "Show whether the user service is installed and running",
		RunE: func(cmd *cobra.Command, args []string) error {
			st := service.GetStatus()
			cmdutil.PrintOutput(st, func() {
				switch {
				case !st.Supported:
					fmt.Println("Not supported on this system.")
				case !st.Installed:
					fmt.Println("Not installed.")
				default:
					state := "stopped"
					if st.Running {
						state = "running"
					}
					fmt.Printf("Installed (%s, %s): %s\n", st.Manager, state, st.Path)
				}
			})
			return nil
		},
	}

	cmd.AddCommand(install, uninstall, status)
	return cmd
}

// installDaemonService installs the service for home, stopping a running daemon over its shutdown RPC first with its terminals kept when it supports that.
func installDaemonService(home, exe, listen string) (service.Status, error) {
	return service.Takeover(home, service.Spec{Binary: exe, Listen: listen, PathEnv: os.Getenv("PATH")}, func(ctx context.Context, _ control.Instance) error {
		cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
		if err != nil {
			return err
		}
		defer cl.Close()
		_, err = cl.ShutdownServer(ctx, cl.ServerInfo().Features.TerminalsSurviveRestart)
		return err
	})
}
