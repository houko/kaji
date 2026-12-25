//go:build !js

package daemoncmd

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/service"
)

// newDaemonServiceCmd manages the launchd/systemd user service that keeps the daemon running after login or boot (Cindy apps/host plist and systemd unit).
func newDaemonServiceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "service", Short: "Run the daemon as a launchd (macOS) or systemd (Linux) user service"}

	var listen string
	var takeover bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Install and start the user service, taking over from a running daemon (its terminals keep running)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("daemon service install"); err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			var st service.Status
			if takeover {
				st, err = installDaemonService(cmdutil.FlagHome, exe, listen)
			} else {
				mgr, oerr := config.Open(cmdutil.FlagHome)
				if oerr != nil {
					return oerr
				}
				st, err = service.Install(service.Spec{Binary: exe, Home: mgr.HomeDir(), Listen: listen, LogPath: mgr.LogPath(), PathEnv: os.Getenv("PATH")})
			}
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
	install.Flags().BoolVar(&takeover, "takeover", true, "Stop a running non-service daemon first (keeping its terminals) and wait until the service daemon is healthy")

	var waitStop bool
	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the user service and remove it",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("daemon service uninstall"); err != nil {
				return err
			}
			st, err := service.Uninstall()
			if err != nil {
				return err
			}
			if waitStop {
				deadline := time.Now().Add(15 * time.Second)
				for time.Now().Before(deadline) {
					if _, ok, _ := control.Find(cmdutil.FlagHome); !ok {
						break
					}
					time.Sleep(200 * time.Millisecond)
				}
				st = service.GetStatus()
			}
			cmdutil.PrintOutput(st, func() { fmt.Println("Removed the daemon service.") })
			return nil
		},
	}
	uninstall.Flags().BoolVar(&waitStop, "wait", false, "Wait until the service's daemon process exits before returning")

	status := &cobra.Command{
		Use:   "status",
		Short: "Show whether the user service is installed and running",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("daemon service status"); err != nil {
				return err
			}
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
	return service.Takeover(home, service.Spec{Binary: exe, Listen: listen, PathEnv: os.Getenv("PATH")}, func(ctx context.Context, inst control.Instance) error {
		cl, err := dialInstance(ctx, inst)
		if err != nil {
			return err
		}
		defer cl.Close()
		_, err = cl.ShutdownServer(ctx, cl.ServerInfo().Features.TerminalsSurviveRestart)
		return err
	})
}
