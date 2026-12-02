//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/config"
	"github.com/yldm/kaji/pkg/protocol"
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
		newForgeCmd(),
	)
	registerExtendedCommands(root)
	root.AddCommand(newRootDaemonAliases()...)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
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
	cl := client.New(client.Options{
		URL:        resolveWSURL(),
		ClientType: protocol.ClientCLI,
		AuthToken:  flagToken,
		// A command that prints live deltas follows an agent it is about to create, before any subscription could name it.
		BroadcastDelivery: handlers.OnStreamEvent != nil,
	}, handlers)
	if err := cl.Connect(ctx); err != nil {
		return nil, err
	}
	return dialTarget(ctx, t, handlers)
}

func newDaemonCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "daemon", Short: "Manage the local Kaji daemon"}

	var listen string
	var desktopManaged bool
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run the Kaji daemon in the foreground",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemonForeground(listen, desktopManaged)
		},
	}
	runCmd.Flags().StringVar(&listen, "listen", "", "Listen address (default 127.0.0.1:6767)")
	runCmd.Flags().BoolVar(&desktopManaged, "desktop-managed", false, "Mark the daemon as launched and managed by the Kaji desktop app")
	_ = runCmd.Flags().MarkHidden("desktop-managed")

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

	cmd.AddCommand(runCmd, newDaemonStatusCmd(), pairCmd, setPassCmd)
	cmd.AddCommand(newDaemonLifecycleCmds()...)
	return cmd
}

func newRunCmd() *cobra.Command {
	var provider, model, mode, cwd, worktree, idempotencyKey string
	var wait bool
	cmd := &cobra.Command{
		Use:   "run <prompt>",
		Short: "Create and run an agent on a workspace or new worktree",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt := strings.Join(args, " ")
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			if strings.Contains(provider, "/") && model == "" {
				parts := strings.SplitN(provider, "/", 2)
				provider, model = parts[0], parts[1]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{
				OnStreamEvent: func(ev protocol.AgentStreamEvent) {
					if wait && !flagJSONOut && ev.Delta != "" {
						fmt.Print(ev.Delta)
					}
				},
				OnCreationUpdate: func(snap protocol.CreationSnapshot) {
					if !flagJSONOut {
						printCreationProgress(snap)
					}
				},
			})
			if err != nil {
				return err
			}
			defer cl.Close()

			wsResp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
				Cwd:            cwd,
				CreateWorktree: worktree != "",
				BranchName:     worktree,
				InitialAgent: &protocol.AgentConfig{
					Provider: provider,
					Model:    model,
					Mode:     mode,
				},
				InitialPrompt:  prompt,
				IdempotencyKey: idempotencyKey,
				Subscribe:      idempotencyKey != "",
			})
			if err != nil {
				return err
			}
			if wait && wsResp.Agent != nil {
				res, err := cl.WaitForFinish(ctx, wsResp.Agent.ID, 300000)
				if err != nil {
					return err
				}
				printOutput(res, func() {
					fmt.Printf("\n[%s] finished (%s)\n", res.Agent.ID, res.Agent.Status)
				})
				return nil
			}
			printOutput(wsResp, func() {
				if wsResp.Agent != nil {
					fmt.Printf("Started agent %s in workspace %s (%s)\n", wsResp.Agent.ID, wsResp.Workspace.ID, wsResp.Workspace.Cwd)
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "demo", "Provider or provider/model (e.g. claude/claude-sonnet-4-6, codex, demo)")
	cmd.Flags().StringVar(&model, "model", "", "Model ID")
	cmd.Flags().StringVar(&mode, "mode", "default", "Execution mode (default, plan, full-access)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Working directory")
	cmd.Flags().StringVar(&worktree, "worktree", "", "Create a git worktree on this branch")
	cmd.Flags().BoolVar(&wait, "wait", false, "Stream output and wait for turn completion")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Make the run safe to retry: rerunning with the same key returns the first result instead of creating again")
	return cmd
}

func newListAgentsCmd(name string) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   name,
		Short: "List managed coding agents",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListAgents(ctx, "", all)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				if len(list) == 0 {
					fmt.Println("No agents found.")
					return
				}
				for _, a := range list {
					fmt.Printf("%-12s %-10s %-10s %s\n", a.ID, a.Status, a.Provider, a.Title)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "Include archived agents")
	return cmd
}

func newSendCmd() *cobra.Command {
	var messageID string
	cmd := &cobra.Command{
		Use:   "send <agent-id> <message>",
		Short: "Send a follow-up prompt to an agent",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			ag, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{
				AgentID:         args[0],
				Text:            strings.Join(args[1:], " "),
				ClientMessageID: messageID,
			})
			if err != nil {
				return err
			}
			printOutput(ag, func() { fmt.Printf("Sent to %s (%s)\n", ag.ID, ag.Status) })
			return nil
		},
	}
	cmd.Flags().StringVar(&messageID, "message-id", "", "Client message ID; resending with the same ID delivers the message only once")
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

func newWaitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "wait <agent-id>",
		Short: "Wait for an agent to finish its current turn",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.WaitForFinish(ctx, args[0], 300000)
			if err != nil {
				return err
			}
			printOutput(res, func() {
				fmt.Println(res.LastMessage)
			})
			return nil
		},
	}
}

func newLogsCmd() *cobra.Command {
	var tail int
	cmd := &cobra.Command{
		Use:   "logs <agent-id>",
		Short: "Print an agent's timeline transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if tail < 0 {
				return fmt.Errorf("invalid --tail %d: want n >= 0", tail)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			tl, err := readTimelineHistory(ctx, cl, args[0], tail)
			if err != nil {
				return err
			}
			printOutput(tl, func() {
				for _, r := range tl.Rows {
					fmt.Printf("[%d %s] %s\n", r.Sequence, r.Item.Type, strings.TrimSpace(r.Item.Text))
				}
			})
			return nil
		},
	}
	cmd.Flags().IntVar(&tail, "tail", 0, "show only the last n entries (0 shows the whole history)")
	return cmd
}

// readTimelineHistory reads an agent's history backward from its tail in bounded pages, keeping the last tail rows when tail > 0.
func readTimelineHistory(ctx context.Context, cl *client.Client, agentID string, tail int) (protocol.FetchTimelineResponse, error) {
	const pageSize = 200
	var out protocol.FetchTimelineResponse
	var cursor *protocol.TimelineCursor
	for {
		limit := pageSize
		if tail > 0 {
			limit = min(pageSize, tail-len(out.Rows))
		}
		dir := protocol.TimelineDirectionTail
		if cursor != nil {
			dir = protocol.TimelineDirectionBefore
		}
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: agentID, Direction: dir, Cursor: cursor, Limit: limit})
		if err != nil {
			return out, err
		}
		if page.Reset || (cursor != nil && page.Epoch != out.Epoch) {
			return out, errors.New("timeline changed while reading history; retry the command")
		}
		if cursor == nil {
			out = page
		} else {
			out.Rows = append(page.Rows, out.Rows...)
		}
		out.HasOlder = page.HasOlder
		if !page.HasOlder || page.StartCursor == nil || (tail > 0 && len(out.Rows) >= tail) {
			return out, nil
		}
		cursor = page.StartCursor
	}
}

func newAgentCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Agent management commands"}
	cmd.AddCommand(newListAgentsCmd("ls"), newRunCmd(), newSendCmd(), newStopCmd(), newWaitCmd(), newLogsCmd())
	return cmd
}

func newProjectCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Project management commands"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListProjects(ctx)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, p := range list {
					fmt.Printf("%-14s %-20s %s\n", p.ID, p.Name, p.Path)
				}
			})
			return nil
		},
	})
	return cmd
}

func newWorkspaceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workspace", Short: "Workspace management commands"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List workspaces",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListWorkspaces(ctx, false)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, w := range list {
					fmt.Printf("%-12s %-18s %-14s %s\n", w.ID, w.Title, w.Branch, w.Cwd)
				}
			})
			return nil
		},
	})
	addWorkspaceLifecycleCommands(cmd)
	return cmd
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
	addTerminalSubcommands(cmd)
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
	addProviderCatalogCommands(cmd)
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
			printOutput(list, func() { printPluginTable(list) })
			return nil
		},
	})
	addPluginRuntimeCommands(cmd)
	return cmd
}
