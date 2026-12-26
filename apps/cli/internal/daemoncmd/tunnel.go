//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewTunnelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tunnel", Short: "Manage Cloudflare Tunnel and Tailscale Funnel"}

	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show tunnel status",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.TunnelStatus(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				for _, t := range list {
					fmt.Printf("%-12s installed=%-5v running=%-5v %s\n", t.Provider, t.Installed, t.Running, t.PublicURL)
				}
			})
			return nil
		},
	})

	var target string
	startCmd := &cobra.Command{
		Use:   "start <cloudflared|tailscale>",
		Short: "Expose local daemon or service over HTTPS tunnel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, err := cl.StartTunnel(ctx, args[0], target)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() { fmt.Printf("Tunnel %s running -> %s\n", st.Provider, st.PublicURL) })
			return nil
		},
	}
	startCmd.Flags().StringVar(&target, "target", "", "Local HTTP URL to expose (default: daemon address)")

	stopCmd := &cobra.Command{
		Use:   "stop <cloudflared|tailscale>",
		Short: "Stop a running tunnel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.StopTunnel(ctx, args[0]); err != nil {
				return err
			}
			cmdutil.PrintDone("stopped", args[0], "Stopped tunnel "+args[0])
			return nil
		},
	}
	cmd.AddCommand(startCmd, stopCmd)
	addTunnelExposureCmds(cmd)
	return cmd
}

func NewSSHTunnelCmd() *cobra.Command {
	var remotePort int
	var localPort int
	var identity string
	var registerHost bool
	var hostName string

	cmd := &cobra.Command{
		Use:   "ssh-tunnel <user@host>",
		Short: "Forward a remote Kaji daemon securely over an SSH tunnel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := strings.TrimSpace(args[0])
			// Another program on a chosen port would answer the readiness check below in place of the tunnel.
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", localPort))
			if err != nil {
				return fmt.Errorf("allocate local port: %w", err)
			}
			localPort = ln.Addr().(*net.TCPAddr).Port
			_ = ln.Close()
			sshBin, err := exec.LookPath("ssh")
			if err != nil {
				return fmt.Errorf("ssh binary not found on PATH: %w", err)
			}
			forward := fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", localPort, remotePort)
			sshArgs := []string{
				"-N",
				"-o", "ExitOnForwardFailure=yes",
				"-o", "ServerAliveInterval=30",
				"-o", "ServerAliveCountMax=3",
				"-L", forward,
			}
			if strings.TrimSpace(identity) != "" {
				sshArgs = append(sshArgs, "-i", identity)
			}
			sshArgs = append(sshArgs, target)

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			proc := exec.CommandContext(ctx, sshBin, sshArgs...)
			proc.Stderr = os.Stderr
			if err := proc.Start(); err != nil {
				return fmt.Errorf("start ssh tunnel: %w", err)
			}

			exited := make(chan error, 1)
			go func() { exited <- proc.Wait() }()
			ended := func(err error) error {
				if ctx.Err() != nil {
					return nil
				}
				return cmp.Or(err, errors.New("ssh closed the tunnel"))
			}

			wsURL := fmt.Sprintf("ws://127.0.0.1:%d/ws", localPort)
			healthURL := fmt.Sprintf("http://127.0.0.1:%d/health", localPort)
			httpCli := &http.Client{Timeout: 1500 * time.Millisecond}

			ready := false
			for i := 0; i < 30; i++ {
				if resp, err := httpCli.Get(healthURL); err == nil {
					_ = resp.Body.Close()
					if resp.StatusCode == http.StatusOK {
						ready = true
						break
					}
				}
				select {
				case err := <-exited:
					return ended(err)
				case <-time.After(300 * time.Millisecond):
				}
			}
			if !ready {
				fmt.Fprintf(os.Stderr, "SSH tunnel started (%s -> %s), remote /health not responding yet.\n", target, wsURL)
			} else {
				fmt.Printf("SSH tunnel ready: %s -> %s\n", target, wsURL)
			}

			if registerHost {
				name := strings.TrimSpace(hostName)
				if name == "" {
					name = "SSH: " + target
				}
				rctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				cl, err := cmdutil.DialClient(rctx, client.EventHandlers{})
				if err == nil {
					var saved protocol.ConnectedHost
					if saved, err = cl.AddHubHost(rctx, protocol.ConnectedHost{Name: name, URL: wsURL}); err == nil {
						fmt.Printf("Registered in Hub Hosts as %q (%s)\n", saved.Name, saved.ID)
					}
					cl.Close()
				}
				cancel()
				if err != nil {
					fmt.Fprintf(os.Stderr, "Not registered in Hub Hosts: %v\n", err)
				}
			}

			fmt.Println("Press Ctrl+C to close the SSH tunnel.")
			return ended(<-exited)
		},
	}
	cmd.Flags().IntVar(&remotePort, "remote-port", 6767, "Remote Kaji daemon port")
	cmd.Flags().IntVar(&localPort, "local-port", 0, "Local port to bind (0 = auto)")
	cmd.Flags().StringVarP(&identity, "identity", "i", "", "SSH identity private key file")
	cmd.Flags().BoolVar(&registerHost, "register", false, "Register forwarded URL into local daemon Hub Hosts")
	cmd.Flags().StringVar(&hostName, "name", "", "Optional display name when using --register")
	return cmd
}
