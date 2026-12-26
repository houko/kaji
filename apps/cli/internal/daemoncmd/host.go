//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

func NewHostCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "host", Short: "Manage connected remote Kaji hosts"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List connected hosts",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			hosts, err := cl.ListHubHosts(ctx)
			if err != nil {
				return err
			}
			hideHostPasswords(hosts)
			cmdutil.PrintOutput(hosts, func() {
				if len(hosts) == 0 {
					fmt.Println("No remote hosts registered.")
					return
				}
				for _, h := range hosts {
					status := h.Status
					if h.Disabled {
						status = "disabled"
					}
					fmt.Printf("%-14s %-10s %-20s %s\n", h.ID, status, h.Name, h.URL)
					if h.Error != "" {
						fmt.Printf("  %s\n", h.Error)
					}
				}
			})
			return nil
		},
	}

	var label, token, sshHost string
	var sshFlags sshTargetFlags
	var bootstrap, asService bool
	addCmd := &cobra.Command{
		Use:   "add <address-or-pairing-link> | --ssh <ssh-host>",
		Short: "Register a remote Kaji daemon host, directly, through an AnyTLS server (anytls://) or over SSH (optionally installing kaji there first with --bootstrap)",
		Args: func(cmd *cobra.Command, args []string) error {
			if sshHost != "" {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if sshHost == "" && (bootstrap || asService) {
				return errors.New("--bootstrap and --service need --ssh")
			}
			var h protocol.ConnectedHost
			if sshHost != "" {
				t, err := sshFlags.target(sshHost)
				if err != nil {
					return err
				}
				if bootstrap {
					if err := runSSHBootstrap(t, asService, false, false); err != nil {
						return err
					}
				}
				h = protocol.ConnectedHost{Name: label, URL: t.URI(), AuthToken: token}
				if h.Name == "" {
					h.Name = t.Host
				}
			} else {
				h = protocol.ConnectedHost{Name: label, URL: args[0], AuthToken: token}
			}
			if offer, err := relay.DecodePairingURL(h.URL); err == nil {
				if offer.TailnetURL != "" {
					return errors.New("open this Tailscale invitation in the native Kaji app")
				}
				if offer.DirectURL == "" {
					return cmdutil.ErrNoPairingAddress
				}
				h.URL = offer.DirectURL
				if h.AuthToken == "" {
					h.AuthToken = offer.AuthToken
				}
				if h.Name == "" {
					h.Name = offer.Hostname
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			saved, err := cl.AddHubHost(ctx, h)
			if err != nil {
				return err
			}
			saved.AuthToken, saved.URL = "", anytls.Redact(saved.URL)
			cmdutil.PrintOutput(saved, func() { fmt.Printf("Added host %s (%s)\n", saved.ID, saved.Name) })
			return nil
		},
	}
	addCmd.Flags().StringVar(&label, "label", "", "Display label")
	addCmd.Flags().StringVar(&token, "auth-token", "", "Optional auth token")
	addCmd.Flags().StringVar(&sshHost, "ssh", "", "Reach the host through ssh: an ssh config alias, [user@]host or ssh:// URI")
	sshFlags.register(addCmd)
	addCmd.Flags().BoolVar(&bootstrap, "bootstrap", false, "Install, upgrade and start kaji on the --ssh host first")
	addCmd.Flags().BoolVar(&asService, "service", false, "With --bootstrap, run the remote daemon as a launchd/systemd user service")

	probeCmd := &cobra.Command{
		Use:   "probe",
		Short: "Probe health and latency of all registered hosts",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			hosts, err := cl.ProbeHubHosts(ctx)
			if err != nil {
				return err
			}
			hideHostPasswords(hosts)
			cmdutil.PrintOutput(hosts, func() {
				for _, h := range hosts {
					fmt.Printf("%-14s %-8s %4dms  %s\n", h.ID, h.Status, h.LatencyMs, h.Name)
				}
			})
			return nil
		},
	}

	rmCmd := &cobra.Command{
		Use:   "rm <host-id>",
		Short: "Remove a registered host, here and on every host that shares its list with this one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.RemoveHubHost(ctx, args[0]); err != nil {
				return err
			}
			cmdutil.PrintDone("removed", args[0], "Removed host "+args[0])
			return nil
		},
	}

	cmd.AddCommand(lsCmd, addCmd, probeCmd, rmCmd, newHostUpdateCmd(), newHostInstallCmd(), newHostWaitingCmd())
	return cmd
}

// hideHostPasswords takes the stored passwords, of the host and of an AnyTLS server on the way to it, out of hosts that are printed. The daemon has to send them, because the desktop app signs in to a host with them.
func hideHostPasswords(hosts []protocol.ConnectedHost) {
	for i, h := range hosts {
		hosts[i].AuthToken, hosts[i].URL = "", anytls.Redact(h.URL)
	}
}

func NewHubCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "hub", Short: "Multi-host hub status and directory sync"}

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show daemon hub status, connected hosts, and active tunnels",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, err := cl.DaemonStatus(ctx)
			if err != nil {
				return err
			}
			hosts, err := cl.ListHubHosts(ctx)
			if err != nil {
				return err
			}
			hideHostPasswords(hosts)
			tuns, err := cl.TunnelStatus(ctx)
			if err != nil {
				return err
			}
			out := map[string]any{"daemon": st, "hosts": hosts, "tunnels": tuns}
			cmdutil.PrintOutput(out, func() {
				fmt.Printf("Server ID: %v · Hosts: %d\n", st["serverId"], len(hosts))
				for _, t := range tuns {
					state := "stopped"
					if t.Running {
						state = "running " + t.PublicURL
					}
					fmt.Printf("  tunnel %-12s %s\n", t.Provider, state)
				}
			})
			return nil
		},
	}

	var dryRun, delExtra bool
	var targetHostID, direction string
	syncCmd := &cobra.Command{
		Use:   "sync <source-dir> <target-dir>",
		Short: "Synchronize workspace files locally or across connected remote hosts",
		Long:  "Make the target directory hold the source's files, comparing them by content. With --peer the second directory is an absolute path on that host, and --direction pull copies from it into the first one. Sync leaves out .git, node_modules, .nsgo, folders behind a link and special files, and links to files too with --peer. It never writes through a link in the target, and --delete never removes what sync leaves out. With --peer a file can have up to 11 MiB, or 5 MiB with --direction pull.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] == "" || args[1] == "" {
				return errors.New("name both directories")
			}
			source, err := cmdutil.WorkingDir(args[0])
			if err != nil {
				return err
			}
			target := args[1]
			if targetHostID == "" {
				if target, err = cmdutil.WorkingDir(target); err != nil {
					return err
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{
				SourceDir:    source,
				TargetDir:    target,
				TargetHostID: targetHostID,
				Direction:    direction,
				DeleteExtra:  delExtra,
				DryRun:       dryRun,
			})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				scope := "local"
				if res.Remote {
					scope = "remote:" + res.HostName
				}
				fmt.Printf("Sync complete (%s, dryRun=%v): copied=%d updated=%d deleted=%d skipped=%d (%d bytes)\n",
					scope, res.DryRun, len(res.Copied), len(res.Updated), len(res.Deleted), res.Skipped, res.Bytes)
			})
			if len(res.LeftOut) > 0 {
				fmt.Fprintf(os.Stderr, "Left out, because the target has a link, a special file or a file of the same name in another spelling in their place: %s\n", strings.Join(res.LeftOut, ", "))
			}
			if delExtra && res.TargetReadError != "" {
				fmt.Fprintf(os.Stderr, "Part of the target could not be read, so extra files may be left there: %s\n", res.TargetReadError)
			}
			return nil
		},
	}
	syncCmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview sync changes without writing files")
	syncCmd.Flags().BoolVar(&delExtra, "delete", false, "Delete the target's files that the source does not have, except what sync leaves out")
	cmdutil.NamedVar(syncCmd.Flags(), &targetHostID, "peer", "Connected remote host ID or name for cross-host sync")
	syncCmd.Flags().StringVar(&direction, "direction", "push", "With --peer: push to the host or pull from it")

	cmd.AddCommand(statusCmd, syncCmd)
	return cmd
}

func NewOnboardCmd() *cobra.Command {
	var listen string
	var startDaemon bool
	cmd := &cobra.Command{
		Use:   "onboard",
		Short: "Configure Kaji daemon settings and display pairing link",
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := OpenLocalConfig("onboard")
			if err != nil {
				return err
			}
			saved, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) {
				if listen != "" {
					c.ListenAddr = listen
				}
			})
			if err != nil {
				return err
			}
			out := map[string]any{"config": saved}
			var started *control.StartResult
			if startDaemon {
				exe, err := os.Executable()
				if err != nil {
					return err
				}
				res, err := control.Start(control.StartOptions{Home: mgr.HomeDir(), Binary: exe})
				if err != nil {
					return err
				}
				started = &res
				out["daemon"] = map[string]any{"spawned": res.Spawned, "pid": res.Instance.PID, "logPath": res.LogPath}
			}
			var restart []string
			if started == nil || !started.Spawned {
				if _, restart, err = ApplyConfig(mgr.HomeDir()); err != nil {
					return err
				}
				if len(restart) > 0 {
					out["restartRequiredPaths"] = restart
				}
			}
			var link string
			if started != nil {
				ctx, cancel := context.WithTimeout(cmd.Context(), cmdutil.RequestTimeout)
				defer cancel()
				target := "ws://" + started.Instance.ListenAddr + "/ws"
				cl := client.New(client.Options{URL: target, AuthToken: config.ReadLocalCredentialForTarget(mgr.HomeDir(), target), ClientType: protocol.ClientCLI}, client.EventHandlers{})
				if err := cl.Connect(ctx); err != nil {
					return err
				}
				defer cl.Close()
				inv, err := cl.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
				if err != nil {
					return err
				}
				link = inv.Link
				out["pairingUrl"] = link
			}
			cmdutil.PrintOutput(out, func() {
				fmt.Printf("Kaji configured at %s\n", mgr.HomeDir())
				fmt.Printf("Listen: %s\n", saved.ListenAddr)
				if len(restart) > 0 {
					fmt.Printf("The running daemon needs a restart for: %s (run: kaji daemon restart)\n", strings.Join(restart, ", "))
				}
				if link == "" {
					return
				}
				if qr, err := cmdutil.TerminalQR(link); err == nil {
					fmt.Print(qr)
				}
				if started != nil {
					fmt.Printf("Daemon running: PID %d (logs: %s)\n", started.Instance.PID, started.LogPath)
				}
				fmt.Printf("Pairing URL:\n%s\n", link)
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "", "Daemon listen address")
	cmd.Flags().BoolVar(&startDaemon, "start", true, "Start the daemon in the background when it is not running")
	return cmd
}
