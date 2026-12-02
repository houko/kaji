//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// --- kaji daemon clients / disconnect ---

func newDaemonClientsCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "clients",
		Short: "List apps and devices connected to the daemon",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			snap, err := cl.ListConnectedClients(ctx, all, false)
			if err != nil {
				return err
			}
			printOutput(snap, func() {
				for _, s := range snap.Sessions {
					name := s.Name
					if name == "" {
						name = string(s.ClientType)
					}
					cur := ""
					if s.IsCurrentSession {
						cur = " (this session)"
					}
					fmt.Printf("%-14s %-10s %-10s %-24s connected %s%s\n", s.SessionID, s.ClientType, s.Transport, name, time.Since(s.ConnectedAt).Round(time.Second), cur)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include CLI and MCP sessions")
	return cmd
}

func newDaemonDisconnectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "disconnect <session-id>",
		Short: "Disconnect a connected app or device",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.DisconnectClient(ctx, protocol.DisconnectClientRequest{SessionID: args[0]}); err != nil {
				return err
			}
			fmt.Printf("Disconnected %s\n", args[0])
			return nil
		},
	}
}

// --- kaji host update ---

func newHostUpdateCmd() *cobra.Command {
	var name, url, relayURL, publicKey, token string
	var disable, enable, replace bool
	cmd := &cobra.Command{
		Use:   "update <host-id>",
		Short: "Change a connected host (label, connection, enabled state, identity)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if disable && enable {
				return errors.New("use either --disable or --enable")
			}
			req := protocol.UpdateConnectedHostRequest{ID: args[0], ReplaceIdentity: replace}
			flags := cmd.Flags()
			if flags.Changed("label") {
				req.Name = &name
			}
			if flags.Changed("url") {
				req.URL = &url
			}
			if flags.Changed("relay-url") {
				req.RelayURL = &relayURL
			}
			if flags.Changed("public-key") {
				req.PublicKey = &publicKey
			}
			if flags.Changed("auth-token") {
				req.AuthToken = &token
			}
			if disable || enable {
				v := disable
				req.Disabled = &v
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			saved, err := cl.UpdateHubHost(ctx, req)
			if err != nil {
				return err
			}
			printOutput(saved, func() { fmt.Printf("Updated host %s (%s): %s\n", saved.ID, saved.Name, saved.Status) })
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "label", "", "Display label")
	cmd.Flags().StringVar(&url, "url", "", "Direct WebSocket URL")
	cmd.Flags().StringVar(&relayURL, "relay-url", "", "Relay URL")
	cmd.Flags().StringVar(&publicKey, "public-key", "", "Daemon public key for relay E2EE")
	cmd.Flags().StringVar(&token, "auth-token", "", "Auth token")
	cmd.Flags().BoolVar(&disable, "disable", false, "Stop the persistent link to this host")
	cmd.Flags().BoolVar(&enable, "enable", false, "Resume the persistent link to this host")
	cmd.Flags().BoolVar(&replace, "replace-identity", false, "Accept a destination whose serverId differs from the pinned one")
	return cmd
}

// --- kaji tunnel providers / exposures / expose / unexpose / script ---

func addTunnelExposureCmds(cmd *cobra.Command) {
	withClient := func(fn func(ctx context.Context, cl *client.Client) error) error {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cl, err := dialClient(ctx, client.EventHandlers{})
		if err != nil {
			return err
		}
		defer cl.Close()
		return fn(ctx, cl)
	}
	printExposure := func(e protocol.TunnelExposure) {
		url := e.URL
		if url == "" {
			url = "-"
		}
		fmt.Printf("%-36s %-12s %-11s %s:%d -> %s\n", e.ID, e.ProviderID, e.State, e.Target.Host, e.Target.Port, url)
	}

	providers := &cobra.Command{
		Use:   "providers",
		Short: "List tunnel providers and whether they are installed",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListTunnelProviders(ctx)
				if err != nil {
					return err
				}
				printOutput(list, func() {
					for _, p := range list {
						state := "available"
						if !p.Available {
							state = "unavailable: " + p.Reason
						}
						fmt.Printf("%-12s %-20s %s\n", p.ID, p.Label, state)
					}
				})
				return nil
			})
		},
	}

	exposures := &cobra.Command{
		Use:   "exposures",
		Short: "List public exposures of local ports",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListTunnelExposures(ctx)
				if err != nil {
					return err
				}
				printOutput(list, func() {
					if len(list) == 0 {
						fmt.Println("No exposures.")
					}
					for _, e := range list {
						printExposure(e)
					}
				})
				return nil
			})
		},
	}

	var provider, host, label, id string
	expose := &cobra.Command{
		Use:   "expose <port>",
		Short: "Expose a local port through a tunnel provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			port, err := strconv.Atoi(args[0])
			if err != nil {
				return fmt.Errorf("invalid port %q", args[0])
			}
			return withClient(func(ctx context.Context, cl *client.Client) error {
				e, err := cl.OpenTunnelExposure(ctx, protocol.TunnelExposureOpenRequest{ID: id, ProviderID: provider, Host: host, Port: port, Label: label})
				if err != nil {
					return err
				}
				printOutput(e, func() { printExposure(e) })
				return nil
			})
		},
	}
	expose.Flags().StringVar(&provider, "provider", "cloudflared", "Tunnel provider (cloudflared, tailscale)")
	expose.Flags().StringVar(&host, "host", "127.0.0.1", "Local host to expose")
	expose.Flags().StringVar(&label, "label", "", "Optional label")
	expose.Flags().StringVar(&id, "id", "", "Optional exposure id (default provider:host:port)")

	unexpose := &cobra.Command{
		Use:   "unexpose <exposure-id>",
		Short: "Close a tunnel exposure",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(func(ctx context.Context, cl *client.Client) error {
				closed, err := cl.CloseTunnelExposure(ctx, args[0])
				if err != nil {
					return err
				}
				if !closed {
					return fmt.Errorf("exposure %q not found", args[0])
				}
				fmt.Printf("Closed %s\n", args[0])
				return nil
			})
		},
	}

	var scriptProvider string
	var scriptClose bool
	script := &cobra.Command{
		Use:   "script <workspace-id> <script-id>",
		Short: "Expose (or with --close, unexpose) a running workspace script's port",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.ScriptTunnelRequest{WorkspaceID: args[0], ScriptID: args[1], ProviderID: scriptProvider}
			return withClient(func(ctx context.Context, cl *client.Client) error {
				if scriptClose {
					closed, err := cl.CloseScriptTunnel(ctx, req)
					if err != nil {
						return err
					}
					if !closed {
						return errors.New("script tunnel not open")
					}
					fmt.Println("Closed script tunnel")
					return nil
				}
				e, err := cl.OpenScriptTunnel(ctx, req)
				if err != nil {
					return err
				}
				printOutput(e, func() { printExposure(e) })
				return nil
			})
		},
	}
	script.Flags().StringVar(&scriptProvider, "provider", "cloudflared", "Tunnel provider")
	script.Flags().BoolVar(&scriptClose, "close", false, "Close the script's tunnel")

	cmd.AddCommand(providers, exposures, expose, unexpose, script)
}

// --- kaji forward ---

func newForwardCmd() *cobra.Command {
	var listen string
	cmd := &cobra.Command{
		Use:   "forward <local-port> <host:port>",
		Short: "Forward a local port to host:port as seen from the daemon, over its network tunnel (works through the relay)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			destHost, destPortStr, err := net.SplitHostPort(args[1])
			if err != nil {
				return fmt.Errorf("destination must be host:port: %w", err)
			}
			destPort, err := strconv.Atoi(destPortStr)
			if err != nil {
				return fmt.Errorf("invalid destination port %q", destPortStr)
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			cl, err := dialClient(dctx, client.EventHandlers{})
			if err != nil {
				cancel()
				return err
			}
			defer cl.Close()
			nt, err := cl.OpenNetTunnel(dctx)
			cancel()
			if err != nil {
				return err
			}
			defer nt.Close()
			ln, err := net.Listen("tcp", net.JoinHostPort(listen, args[0]))
			if err != nil {
				return err
			}
			go func() {
				<-ctx.Done()
				_ = ln.Close()
			}()
			fmt.Printf("Forwarding %s -> %s through the daemon. Press Ctrl+C to stop.\n", ln.Addr(), args[1])
			for {
				local, err := ln.Accept()
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return err
				}
				go func() {
					defer local.Close()
					octx, ocancel := context.WithTimeout(ctx, 15*time.Second)
					remote, err := nt.Dial(octx, destHost, destPort)
					ocancel()
					if err != nil {
						fmt.Fprintf(os.Stderr, "forward: %v\n", err)
						return
					}
					defer remote.Close()
					done := make(chan struct{})
					go func() {
						_, _ = io.Copy(remote, local)
						if cw, ok := remote.(interface{ CloseWrite() error }); ok {
							_ = cw.CloseWrite()
						}
						close(done)
					}()
					_, _ = io.Copy(local, remote)
					<-done
				}()
			}
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1", "Local address to listen on")
	return cmd
}
