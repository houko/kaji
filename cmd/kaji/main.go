//go:build !js

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/config"
	"github.com/yldm/kaji/pkg/daemon/server"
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
	root := &cobra.Command{
		Use:   "kaji",
		Short: "Kaji — cross-platform coding agent orchestrator & daemon CLI",
	}
	root.PersistentFlags().StringVar(&flagHost, "host", "", "Daemon host:port or ws:// URL (default: auto-discover or 127.0.0.1:6767)")
	root.PersistentFlags().StringVar(&flagHome, "home", "", "Kaji home directory ($KAJI_HOME)")
	root.PersistentFlags().StringVar(&flagToken, "token", "", "Daemon password/auth token")
	root.PersistentFlags().BoolVar(&flagJSONOut, "json", false, "Output raw JSON")

	// Top-level Docker-style shortcuts
	root.AddCommand(
		newRunCmd(),
		newListAgentsCmd("ls"),
		newSendCmd(),
		newStopCmd(),
		newWaitCmd(),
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
	root.AddCommand(newMetadataCmd())

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func resolveWSURL() string {
	if flagHost != "" {
		if strings.HasPrefix(flagHost, "ws://") || strings.HasPrefix(flagHost, "wss://") {
			return flagHost
		}
		return "ws://" + flagHost + "/ws"
	}
	if cfgMgr, err := config.Open(flagHome); err == nil {
		if rec, err := cfgMgr.ReadPID(); err == nil && rec.ListenAddr != "" {
			return "ws://" + rec.ListenAddr + "/ws"
		}
		if addr := cfgMgr.Config().ListenAddr; addr != "" {
			return "ws://" + addr + "/ws"
		}
	}
	return "ws://127.0.0.1:6767/ws"
}

func dialClient(ctx context.Context, handlers client.EventHandlers) (*client.Client, error) {
	cl := client.New(client.Options{
		URL:        resolveWSURL(),
		ClientType: protocol.ClientCLI,
		AuthToken:  flagToken,
	}, handlers)
	if err := cl.Connect(ctx); err != nil {
		return nil, err
	}
	return cl, nil
}

func printOutput(v any, human func()) {
	if flagJSONOut {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return
	}
	human()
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

	cmd.AddCommand(runCmd, statusCmd, pairCmd, setPassCmd)
	return cmd
}

func newRunCmd() *cobra.Command {
	var provider, model, mode, cwd, worktree string
	var wait, newWorkspace bool
	cmd := &cobra.Command{
		Use:   "run <prompt>",
		Short: "Create and run an agent on a workspace or new worktree",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt := strings.Join(args, " ")
			explicitCwd := cwd != ""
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
			})
			if err != nil {
				return err
			}
			defer cl.Close()

			// From inside an agent (or a workspace terminal), run creates a subagent in the same workspace instead of minting a new one.
			if !newWorkspace && worktree == "" {
				if target, ok := resolveRunTarget(ctx, cl); ok {
					// An explicit --cwd wins; otherwise the daemon uses the caller's or the workspace's directory.
					agentCwd := ""
					if explicitCwd {
						agentCwd = cwd
					}
					ag, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{
						WorkspaceID: target.workspaceID,
						Cwd:         agentCwd,
						Config: protocol.AgentConfig{
							Provider: provider,
							Model:    model,
							Mode:     mode,
						},
						Prompt:         prompt,
						CallerAgentID:  target.callerAgentID,
						NotifyOnFinish: target.callerAgentID != "" && !wait,
					})
					if err != nil {
						return err
					}
					return finishRun(ctx, cl, ag, wait)
				}
			}

			wsResp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
				Cwd:            cwd,
				CreateWorktree: worktree != "",
				BranchName:     worktree,
				InitialAgent: &protocol.AgentConfig{
					Provider: provider,
					Model:    model,
					Mode:     mode,
				},
				InitialPrompt: prompt,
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
	cmd.Flags().BoolVar(&newWorkspace, "new-workspace", false, "Always create a new workspace, even when run from inside an agent or workspace terminal")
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
	var behavior string
	var notify bool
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
			caller := resolveCallerAgentID(ctx, cl)
			ag, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{
				AgentID:            args[0],
				Text:               strings.Join(args[1:], " "),
				SourceAgentID:      caller,
				ActiveTurnBehavior: behavior,
				NotifyOnFinish:     notify && caller != "",
			})
			if err != nil {
				return err
			}
			printOutput(ag, func() { fmt.Printf("Sent to %s (%s)\n", ag.ID, ag.Status) })
			return nil
		},
	}
	cmd.Flags().StringVar(&behavior, "behavior", "", "For a running agent: queue (default) waits for the turn to end, steer joins it, interrupt replaces it")
	cmd.Flags().BoolVar(&notify, "notify", false, "From an agent ($KAJI_AGENT_ID set): get a message when the recipient finishes this work")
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
	return &cobra.Command{
		Use:   "logs <agent-id>",
		Short: "Print an agent's timeline transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: args[0], Limit: 200})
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
}

func newAgentCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Agent management commands"}
	cmd.AddCommand(newListAgentsCmd("ls"), newRunCmd(), newSendCmd(), newStopCmd(), newWaitCmd(), newLogsCmd())
	cmd.AddCommand(newAgentBackgroundCmd(), newAgentSubagentsCmd())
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

func newPermitCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "permit", Short: "Respond to pending agent permission requests"}
	cmd.AddCommand(&cobra.Command{
		Use:   "allow <agent-id> <permission-id>",
		Short: "Allow a pending tool permission",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			return cl.ResolvePermission(ctx, protocol.PermissionResponseRequest{
				AgentID:      args[0],
				PermissionID: args[1],
				Decision:     protocol.PermissionAllowOnce,
			})
		},
	}, &cobra.Command{
		Use:   "deny <agent-id> <permission-id>",
		Short: "Deny a pending tool permission",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			return cl.ResolvePermission(ctx, protocol.PermissionResponseRequest{
				AgentID:      args[0],
				PermissionID: args[1],
				Decision:     protocol.PermissionDeny,
			})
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
