//go:build !js

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/config"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/relay"
)

var (
	flagHost    string
	flagHome    string
	flagToken   string
	flagJSONOut bool
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "kaji",
		Short: "Kaji — cross-platform coding agent orchestrator & daemon CLI",
	}
	root.PersistentFlags().StringVar(&flagHost, "host", "", "Daemon host:port, ws:// URL or pairing link ($KAJI_HOST; default: auto-discover or 127.0.0.1:6767)")
	root.PersistentFlags().StringVar(&flagHome, "home", "", "Kaji home directory ($KAJI_HOME)")
	root.PersistentFlags().StringVar(&flagToken, "token", "", "Daemon password/auth token")
	root.PersistentFlags().BoolVar(&flagJSONOut, "json", false, "Output raw JSON (alias for --format json)")
	root.PersistentFlags().StringVarP(&flagFormat, "format", "o", formatTable, "Output format: table, json, yaml")
	root.PersistentFlags().BoolVarP(&flagQuiet, "quiet", "q", false, "Minimal output (IDs only)")
	root.PersistentFlags().BoolVar(&flagNoHeaders, "no-headers", false, "Omit table headers")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		return validateOutputFlags()
	}
	rootFlagChanged = func(name string) bool { return root.PersistentFlags().Changed(name) }

	// Top-level Docker-style shortcuts
	root.AddCommand(
		newRunCmd(),
		newListAgentsCmd("ls"),
		newSendCmd(),
		newStopCmd(),
		newWaitCmd(),
		newAttachCmd(),
		newInspectCmd(),
		newImportCmd(),
		newDeleteAgentCmd(),
		newArchiveAgentCmd(),
		newLogsCmd(),
		newDaemonCmd(),
		newAgentCmd(),
		newProjectCmd(),
		newWorkspaceCmd(),
		newTerminalCmd(),
		newScheduleCmd(),
		newProviderCmd(),
		newPermitCmd(),
		newPluginCmd(),
	)
	registerExtendedCommands(root)
	return root
}

// resolveWSURL returns the WebSocket URL the CLI will dial first (used for display and the hooks endpoint).
func resolveWSURL() string {
	t, err := resolveDaemonTarget()
	if err != nil {
		return localWSURL()
	}
	return t.primary.URL
}

func dialClient(ctx context.Context, handlers client.EventHandlers) (*client.Client, error) {
	t, err := resolveDaemonTarget()
	if err != nil {
		return nil, err
	}
	return dialTarget(ctx, t, handlers)
}

func newDaemonCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "daemon", Short: "Manage the local Kaji daemon"}

	var listen string
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run the Kaji daemon in the foreground",
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := server.Start(server.Options{
				HomeDir:    flagHome,
				ListenAddr: listen,
			})
			if err != nil {
				return err
			}
			defer d.Close()
			fmt.Printf("Kaji daemon v%s listening on %s (serverId=%s)\n", server.Version, d.WSURL(), d.ServerID())
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
			<-sigCh
			fmt.Println("\nShutting down Kaji daemon...")
			return nil
		},
	}
	runCmd.Flags().StringVar(&listen, "listen", "", "Listen address (default 127.0.0.1:6767)")

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Check daemon status",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			defer cl.Close()
			st, err := cl.DaemonStatus(ctx)
			if err != nil {
				return err
			}
			printOutput(st, func() {
				fmt.Printf("Daemon online · %s · serverId=%v · agents=%v · terminals=%v\n",
					resolveWSURL(), st["serverId"], st["agents"], st["terminals"])
			})
			return nil
		},
	}

	pairCmd := &cobra.Command{
		Use:   "pair",
		Short: "Print a pairing link for mobile or remote clients",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			offer, err := cl.GetPairingOffer(ctx)
			if err != nil {
				return err
			}
			link, err := relay.EncodePairingURL(offer)
			if err != nil {
				return err
			}
			printOutput(map[string]any{"offer": offer, "url": link}, func() {
				if qr, err := terminalQR(link); err == nil {
					fmt.Print(qr)
				}
				fmt.Println("Pairing link:")
				fmt.Println(link)
			})
			return nil
		},
	}

	setPassCmd := &cobra.Command{
		Use:   "set-password <password>",
		Short: "Configure daemon password authentication",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := config.Open(flagHome)
			if err != nil {
				return err
			}
			if err := mgr.SetPassword(args[0]); err != nil {
				return err
			}
			fmt.Println("Daemon password updated.")
			return nil
		},
	}

	cmd.AddCommand(runCmd, statusCmd, pairCmd, setPassCmd, newDaemonClientsCmd(), newDaemonDisconnectCmd())
	return cmd
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <agent-id>",
		Short: "Abort a running agent turn",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.AbortAgent(ctx, args[0]); err != nil {
				return err
			}
			fmt.Printf("Stopped %s\n", args[0])
			return nil
		},
	}
}

func newTerminalCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "terminal", Short: "PTY terminal commands"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List active terminals",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListTerminals(ctx, "")
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, t := range list {
					fmt.Printf("%-12s %-16s %s\n", t.ID, t.Title, t.Cwd)
				}
			})
			return nil
		},
	})
	return cmd
}

func newScheduleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "schedule", Short: "Scheduled agent commands"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List schedules",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListSchedules(ctx)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, s := range list {
					fmt.Printf("%-14s %-16s %-20s %s\n", s.ID, s.Cron, s.Name, s.Provider)
				}
			})
			return nil
		},
	})
	return cmd
}

func newProviderCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "provider", Short: "Inspect coding agent providers"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List available providers and status",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListProviders(ctx)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, p := range list {
					fmt.Printf("%-12s %-12s %s\n", p.Provider, p.Status, p.Label)
				}
			})
			return nil
		},
	})
	return cmd
}

func newPluginCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "plugin", Short: "Manage Kaji plugins"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List installed plugins",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListPlugins(ctx)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, p := range list {
					fmt.Printf("%-16s %-8s %s\n", p.ID, p.Version, p.Name)
				}
			})
			return nil
		},
	}, &cobra.Command{
		Use:   "add <dir>",
		Short: "Install a plugin from a local directory",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			p, err := cl.InstallPluginDir(ctx, args[0])
			if err != nil {
				return err
			}
			fmt.Printf("Installed plugin %s (%s)\n", p.ID, p.Version)
			return nil
		},
	})
	return cmd
}
