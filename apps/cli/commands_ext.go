//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/config"
	"github.com/yldm/kaji/packages/daemon/control"
	"github.com/yldm/kaji/packages/daemon/terminal"
	"github.com/yldm/kaji/packages/daemon/terminal/agenthooks"
	"github.com/yldm/kaji/packages/protocol"
	"github.com/yldm/kaji/packages/relay"
)

func registerExtendedCommands(root *cobra.Command) {
	root.AddCommand(
		newCloneCmd(),
		newHeartbeatCmd(),
		newHooksCmd(),
		newHostCmd(),
		newHubCmd(),
		newOnboardCmd(),
		newOpenCmd(),
		newScriptCmd(),
		newSpeechCmd(),
		newUsageCmd(),
		newWorktreeCmd(),
		newWorkflowCmd(),
		newTunnelCmd(),
		newSearchCmd(),
		newProfileCmd(),
		newSkillCmd(),
		newRelayCmd(),
		newSSHTunnelCmd(),
		newPTYWorkerCmd(),
		newCheckoutCmd(),
		newPRCmd(),
		newBoardCmd(),
		newBotCmd(),
		newForwardCmd(),
		newMirrorCmd(),
		newSecretCmd(),
	)
}

func newRelayCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "relay", Short: "Run a standalone E2EE Noise NK rendezvous relay server"}
	var listenAddr string
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the blind E2EE WebSocket rendezvous relay server",
		RunE: func(cmd *cobra.Command, args []string) error {
			srv := relay.NewRendezvousServer()
			fmt.Printf("Kaji E2EE Relay listening on %s (/ws, /health)\n", listenAddr)
			return http.ListenAndServe(listenAddr, srv)
		},
	}
	serveCmd.Flags().StringVar(&listenAddr, "listen", "0.0.0.0:8787", "Address to listen on")
	cmd.AddCommand(serveCmd)
	return cmd
}

func newCloneCmd() *cobra.Command {
	var dir, proto string
	cmd := &cobra.Command{
		Use:   "clone <owner/repo|url>",
		Short: "Clone a GitHub repository and register it as a Kaji project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			path, proj, err := cl.CloneRepo(ctx, args[0], dir, proto)
			if err != nil {
				return err
			}
			printOutput(map[string]any{"path": path, "project": proj}, func() {
				fmt.Printf("Cloned %s into %s\n", args[0], path)
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "Target directory path")
	cmd.Flags().StringVar(&proto, "protocol", "https", "Clone protocol (https or ssh)")
	return cmd
}

// heartbeatAgentID resolves the agent a heartbeat targets: --agent, else KAJI_AGENT_ID of the calling agent.
func heartbeatAgentID(flagAgent string) (string, error) {
	if id := strings.TrimSpace(flagAgent); id != "" {
		return id, nil
	}
	if id := strings.TrimSpace(os.Getenv("KAJI_AGENT_ID")); id != "" {
		return id, nil
	}
	return "", errors.New("--agent is required outside a Kaji agent (KAJI_AGENT_ID is not set)")
}

func requireOwnedHeartbeat(ctx context.Context, cl *client.Client, id, agentID string) (protocol.Schedule, error) {
	sc, err := findSchedule(ctx, cl, id)
	if err != nil {
		return sc, err
	}
	if !sc.TargetsAgent() || sc.TargetAgentID != agentID {
		return sc, fmt.Errorf("heartbeat %s does not belong to agent %s", id, agentID)
	}
	return sc, nil
}

func newHeartbeatCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "heartbeat", Short: "Manage recurring prompts sent to an existing agent"}

	var cadence scheduleCadenceFlags
	var agentFlag, name, expiresIn string
	var maxRuns int
	createCmd := &cobra.Command{
		Use:   "create <prompt>",
		Short: "Create a heartbeat that re-prompts an agent on a cadence",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID, err := heartbeatAgentID(agentFlag)
			if err != nil {
				return err
			}
			if name == "" {
				name = "Heartbeat"
			}
			sc := protocol.Schedule{Name: name, Prompt: strings.Join(args, " "), TargetAgentID: agentID}
			if err := cadence.apply(&sc, true); err != nil {
				return err
			}
			if maxRuns < 0 {
				return errors.New("--max-runs must be a positive integer")
			}
			sc.MaxRuns = maxRuns
			if expiresIn != "" {
				exp, err := parseExpiresIn(expiresIn)
				if err != nil {
					return err
				}
				sc.ExpiresAt = exp
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				saved, err := cl.CreateSchedule(ctx, sc)
				if err != nil {
					return err
				}
				printOutput(saved, func() { fmt.Printf("Created heartbeat %s (%s)\n", saved.ID, saved.CadenceLabel()) })
				return nil
			})
		},
	}
	cadence.register(createCmd)
	createCmd.Flags().StringVar(&agentFlag, "agent", "", "Target agent ID (default: $KAJI_AGENT_ID)")
	createCmd.Flags().StringVar(&name, "name", "", "Heartbeat name")
	createCmd.Flags().IntVar(&maxRuns, "max-runs", 0, "Complete the heartbeat after this many runs")
	createCmd.Flags().StringVar(&expiresIn, "expires-in", "", "Complete the heartbeat after this duration (e.g. 2h)")

	var updCadence scheduleCadenceFlags
	var updAgent string
	updateCmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Change a heartbeat's cadence",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID, err := heartbeatAgentID(updAgent)
			if err != nil {
				return err
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				sc, err := requireOwnedHeartbeat(ctx, cl, args[0], agentID)
				if err != nil {
					return err
				}
				if err := updCadence.apply(&sc, true); err != nil {
					return err
				}
				saved, err := cl.UpdateSchedule(ctx, sc)
				if err != nil {
					return err
				}
				printOutput(saved, func() { fmt.Printf("Updated heartbeat %s (%s)\n", saved.ID, saved.CadenceLabel()) })
				return nil
			})
		},
	}
	updCadence.register(updateCmd)
	updateCmd.Flags().StringVar(&updAgent, "agent", "", "Owning agent ID (default: $KAJI_AGENT_ID)")

	var lsAgent string
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List heartbeats",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListSchedules(ctx)
				if err != nil {
					return err
				}
				filter := strings.TrimSpace(lsAgent)
				if filter == "" {
					filter = strings.TrimSpace(os.Getenv("KAJI_AGENT_ID"))
				}
				var out []protocol.Schedule
				for _, s := range list {
					if s.TargetsAgent() && (filter == "" || s.TargetAgentID == filter) {
						out = append(out, s)
					}
				}
				printOutput(out, func() {
					if len(out) == 0 {
						fmt.Println("No heartbeats configured.")
						return
					}
					for _, s := range out {
						printScheduleRow(s)
					}
				})
				return nil
			})
		},
	}
	lsCmd.Flags().StringVar(&lsAgent, "agent", "", "Only heartbeats for this agent (default: $KAJI_AGENT_ID when set)")

	var delAgent string
	delCmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a heartbeat",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID, err := heartbeatAgentID(delAgent)
			if err != nil {
				return err
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				if _, err := requireOwnedHeartbeat(ctx, cl, args[0], agentID); err != nil {
					return err
				}
				if err := cl.DeleteSchedule(ctx, args[0]); err != nil {
					return err
				}
				fmt.Printf("Deleted heartbeat %s\n", args[0])
				return nil
			})
		},
	}
	delCmd.Flags().StringVar(&delAgent, "agent", "", "Owning agent ID (default: $KAJI_AGENT_ID)")

	cmd.AddCommand(createCmd, updateCmd, lsCmd, delCmd)
	return cmd
}

func newHooksCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hooks <agent> <event>",
		Short: "Report an agent hook event's activity to the Kaji terminal it runs in",
		Long:  "Run by the hooks Kaji installs into Claude Code, Codex and OpenCode. Inside a Kaji terminal it maps the event to running, idle or needs-input and reports it to the terminal's activity endpoint; elsewhere it forwards the raw event to the local daemon's /hooks/activity. Failures are ignored, so hooks never break the agent.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			terminalID := os.Getenv("KAJI_TERMINAL_ID")
			token := os.Getenv("KAJI_ACTIVITY_TOKEN")
			url := os.Getenv("KAJI_TERMINAL_ACTIVITY_URL")
			if terminalID != "" && token != "" && url != "" {
				state := agenthooks.ResolveActivity(args[0], args[1], readHookInput)
				if state == "" {
					return nil
				}
				payload, _ := json.Marshal(protocol.TerminalActivityReport{TerminalID: terminalID, Token: token, State: state})
				cli := &http.Client{Timeout: 500 * time.Millisecond}
				resp, err := cli.Post(url, "application/json", bytes.NewReader(payload))
				if err == nil {
					_ = resp.Body.Close()
				}
				return nil
			}
			// Terminals without an activity token (started before activity endpoints existed) and hooks outside Kaji terminals report through the daemon's authenticated /hooks/activity route.
			if url == "" || token == "" {
				ws := resolveWSURL()
				url = strings.Replace(strings.Replace(ws, "wss://", "https://", 1), "ws://", "http://", 1)
				url = strings.TrimSuffix(url, "/ws") + "/hooks/activity"
			}
			payload, _ := json.Marshal(map[string]string{
				"terminalId": terminalID,
				"provider":   args[0],
				"event":      args[1],
				"state":      hookActivityState(args[0], args[1], os.Stdin),
			})
			req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
			if err != nil {
				return nil
			}
			req.Header.Set("Content-Type", "application/json")
			if authToken := localAuthToken(url); authToken != "" {
				req.Header.Set("Authorization", "Bearer "+authToken)
			}
			cli := &http.Client{Timeout: 800 * time.Millisecond}
			resp, err := cli.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
			return nil
		},
	}
}

// readHookInput reads the JSON an agent pipes to its hook, giving up after a moment so a hook never hangs the agent; a terminal on stdin gives nothing.
func readHookInput() string {
	if st, err := os.Stdin.Stat(); err != nil || st.Mode()&os.ModeCharDevice != 0 {
		return ""
	}
	ch := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		ch <- b
	}()
	select {
	case b := <-ch:
		return string(b)
	case <-time.After(500 * time.Millisecond):
		return ""
	}
}

func newHostCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "host", Short: "Manage connected remote Kaji hosts"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List connected hosts",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			hosts, err := cl.ListHubHosts(ctx)
			if err != nil {
				return err
			}
			printOutput(hosts, func() {
				if len(hosts) == 0 {
					fmt.Println("No remote hosts registered.")
					return
				}
				for _, h := range hosts {
					fmt.Printf("%-14s %-10s %-20s %s\n", h.ID, h.Status, h.Name, h.URL)
				}
			})
			return nil
		},
	}

	var label, token, sshHost string
	var sshFlags sshTargetFlags
	var bootstrap, asService bool
	addCmd := &cobra.Command{
		Use:   "add <url-or-pairing-link> | --ssh <ssh-host>",
		Short: "Register a remote Kaji daemon host, directly or over SSH (optionally installing kaji there first with --bootstrap)",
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
					if err := runSSHBootstrap(t, asService, false); err != nil {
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
				h.URL = offer.DirectURL
				h.RelayURL = offer.RelayURL
				h.PublicKey = offer.DaemonPublicKey
				if h.Name == "" {
					h.Name = offer.Hostname
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			saved, err := cl.AddHubHost(ctx, h)
			if err != nil {
				return err
			}
			printOutput(saved, func() { fmt.Printf("Added host %s (%s)\n", saved.ID, saved.Name) })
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
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			hosts, err := cl.ProbeHubHosts(ctx)
			if err != nil {
				return err
			}
			printOutput(hosts, func() {
				for _, h := range hosts {
					fmt.Printf("%-14s %-8s %4dms  %s\n", h.ID, h.Status, h.LatencyMs, h.Name)
				}
			})
			return nil
		},
	}

	rmCmd := &cobra.Command{
		Use:   "rm <host-id>",
		Short: "Remove a registered host",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.RemoveHubHost(ctx, args[0]); err != nil {
				return err
			}
			fmt.Printf("Removed host %s\n", args[0])
			return nil
		},
	}

	cmd.AddCommand(lsCmd, addCmd, probeCmd, rmCmd, newHostUpdateCmd(), newHostInstallCmd())
	return cmd
}

func newHubCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "hub", Short: "Multi-host hub status and directory sync"}

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show daemon hub status, connected hosts, and active tunnels",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, _ := cl.DaemonStatus(ctx)
			hosts, _ := cl.ListHubHosts(ctx)
			tuns, _ := cl.TunnelStatus(ctx)
			out := map[string]any{"daemon": st, "hosts": hosts, "tunnels": tuns}
			printOutput(out, func() {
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
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{
				SourceDir:    args[0],
				TargetDir:    args[1],
				TargetHostID: targetHostID,
				Direction:    direction,
				DeleteExtra:  delExtra,
				DryRun:       dryRun,
			})
			if err != nil {
				return err
			}
			printOutput(res, func() {
				scope := "local"
				if res.Remote {
					scope = "remote:" + res.HostName
				}
				fmt.Printf("Sync complete (%s, dryRun=%v): copied=%d updated=%d deleted=%d skipped=%d (%d bytes)\n",
					scope, res.DryRun, len(res.Copied), len(res.Updated), len(res.Deleted), res.Skipped, res.Bytes)
			})
			return nil
		},
	}
	syncCmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview sync changes without writing files")
	syncCmd.Flags().BoolVar(&delExtra, "delete", false, "Delete files in target not present in source")
	syncCmd.Flags().StringVar(&targetHostID, "host", "", "Connected remote host ID or name for cross-host sync")
	syncCmd.Flags().StringVar(&direction, "direction", "push", "Remote sync direction: push or pull")

	cmd.AddCommand(statusCmd, syncCmd)
	return cmd
}

func newOnboardCmd() *cobra.Command {
	var listen string
	var enableRelay, startDaemon bool
	cmd := &cobra.Command{
		Use:   "onboard",
		Short: "Configure Kaji daemon settings and display pairing link",
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := config.Open(flagHome)
			if err != nil {
				return err
			}
			saved, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) {
				if listen != "" {
					c.ListenAddr = listen
				}
				c.RelayEnabled = enableRelay
			})
			if err != nil {
				return err
			}
			offer := mgr.PairingOffer(saved.ListenAddr)
			link, _ := relay.EncodePairingURL(offer)
			out := map[string]any{"config": saved, "pairingUrl": link}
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
			printOutput(out, func() {
				fmt.Printf("Kaji configured at %s\n", mgr.HomeDir())
				fmt.Printf("Listen: %s · Relay enabled: %v\n", saved.ListenAddr, saved.RelayEnabled)
				if qr, err := terminalQR(link); err == nil {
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
	cmd.Flags().BoolVar(&enableRelay, "relay", true, "Enable Noise NK encrypted relay")
	cmd.Flags().BoolVar(&startDaemon, "start", true, "Start the daemon in the background when it is not running")
	return cmd
}

func newOpenCmd() *cobra.Command {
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
			if cl, err := dialClient(ctx, client.EventHandlers{}); err == nil {
				defer cl.Close()
				_, _ = cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: abs})
			}
			if runtime.GOOS == "darwin" {
				if err := exec.Command("open", "-a", "Kaji", abs).Start(); err == nil {
					fmt.Printf("Opened %s in Kaji\n", abs)
					return nil
				}
			}
			fmt.Printf("Workspace ready: %s\n", abs)
			return nil
		},
	}
}

func newScriptCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "script", Short: "Manage workspace scripts and dev servers"}
	var cwd, wsID string

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List workspace scripts",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListScripts(ctx, wsID, cwd)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, s := range list {
					state := "stopped"
					if s.Running {
						state = fmt.Sprintf("running (pid=%d port=%d)", s.PID, s.Port)
					}
					fmt.Printf("%-16s %-24s %s\n", s.ScriptID, state, s.Command)
				}
			})
			return nil
		},
	}
	lsCmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
	lsCmd.Flags().StringVar(&wsID, "workspace", "", "Workspace ID")

	startCmd := &cobra.Command{
		Use:   "start <script-id>",
		Short: "Start a workspace script",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, err := cl.StartScript(ctx, wsID, cwd, args[0])
			if err != nil {
				return err
			}
			printOutput(st, func() { fmt.Printf("Started %s (pid=%d)\n", st.Name, st.PID) })
			return nil
		},
	}
	startCmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
	startCmd.Flags().StringVar(&wsID, "workspace", "", "Workspace ID")

	stopCmd := &cobra.Command{
		Use:   "stop <script-id>",
		Short: "Stop a running workspace script",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.StopScript(ctx, wsID, args[0]); err != nil {
				return err
			}
			fmt.Printf("Stopped script %s\n", args[0])
			return nil
		},
	}
	stopCmd.Flags().StringVar(&wsID, "workspace", "", "Workspace ID")

	cmd.AddCommand(lsCmd, startCmd, stopCmd)
	return cmd
}

func newSpeechCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "speech", Short: "Inspect speech/voice providers and test TTS"}
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show STT/TTS readiness",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, err := cl.SpeechStatus(ctx)
			if err != nil {
				return err
			}
			printOutput(st, func() {
				fmt.Printf("STT: %s (ready=%v) · TTS: %s (ready=%v) · Voice: %s\n",
					st.STTProvider, st.STTReady, st.TTSProvider, st.TTSReady, st.Voice)
			})
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "say <text>",
		Short: "Synthesize speech via configured TTS provider",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.SpeechSynthesize(ctx, protocol.SpeechSynthesizeRequest{Text: strings.Join(args, " ")})
			if err != nil {
				return err
			}
			printOutput(res, func() { fmt.Printf("Synthesized via %s (local=%v)\n", res.Provider, res.SpokenLocal) })
			return nil
		},
	})
	cmd.AddCommand(newSpeechModelsCmd(), newSpeechDictateCmd())
	return cmd
}

func newUsageCmd() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show provider quota, token, and spend usage across all sources",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			snaps, err := cl.UsageSnapshot(ctx, refresh)
			if err != nil {
				return err
			}
			printOutput(snaps, func() {
				for _, u := range snaps {
					fmt.Printf("%-14s %-11s %5.1f%%  $%.4f  sessions=%d  %s\n",
						u.Label, u.Status, u.UsedPercent, u.CostUSD, u.Sessions, u.Plan)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Bypass cache and fetch fresh usage")
	return cmd
}

func newWorktreeCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "worktree", Short: "Manage git worktrees"}
	var cwd, branch, base, mode, newBranch string
	var prNumber int
	var force bool

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List git worktrees",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListWorktrees(ctx, cwd)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, w := range list {
					fmt.Printf("%-24s %s\n", w.Branch, w.Path)
				}
			})
			return nil
		},
	}
	lsCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")

	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new git worktree (honoring .worktreeinclude)",
		Long:  "Create a git worktree. Without --mode, --branch is created off --base (or reused when it exists). --mode branch-off creates --new-branch off --base (or off --pr-number's head); --mode checkout-branch checks out --branch, fetching it from its remote when it only exists there; --mode checkout-pr checks out pull request --pr-number, forks included.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			req, err := worktreeCreateRequest(cwd, mode, branch, newBranch, base, prNumber)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.CreateWorktreeWithOptions(ctx, req)
			if err != nil {
				return err
			}
			printOutput(res, func() {
				fmt.Println(res.Path)
				if res.UntrustedSource != nil {
					fmt.Printf("Setup hooks skipped: PR #%d comes from %s\n", res.UntrustedSource.Number, res.UntrustedSource.HeadRepository)
				}
			})
			return nil
		},
	}
	createCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	createCmd.Flags().StringVar(&mode, "mode", "", "branch-off, checkout-branch, or checkout-pr")
	createCmd.Flags().StringVar(&branch, "branch", "", "Branch to create (no --mode) or check out (checkout-branch)")
	createCmd.Flags().StringVar(&newBranch, "new-branch", "", "Branch to create (branch-off)")
	createCmd.Flags().StringVar(&base, "base", "", "Base branch")
	createCmd.Flags().IntVar(&prNumber, "pr-number", 0, "Pull request number (checkout-pr, or branch-off from its head)")

	archiveCmd := &cobra.Command{
		Use:   "archive <name>",
		Short: "Remove a worktree's directory and keep its branch",
		Long:  "Archive a worktree by path, directory name, or branch. Its branch is kept; a worktree with uncommitted changes, or with gitignored files the main checkout has no copy of (an edited .env), is refused unless --force. Workspaces on the worktree are archived too.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.ArchiveWorktree(ctx, protocol.WorktreeArchiveRequest{RepoRoot: cwd, Name: args[0], Force: force})
			if err != nil {
				return err
			}
			printOutput(res, func() {
				fmt.Printf("Archived %s (branch %s kept)\n", res.Path, res.Branch)
			})
			return nil
		},
	}
	archiveCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	archiveCmd.Flags().BoolVar(&force, "force", false, "Archive even with uncommitted changes or local files at risk, discarding them")

	rmCmd := &cobra.Command{
		Use:   "rm <worktree-dir>",
		Short: "Remove a git worktree",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.RemoveWorktree(ctx, cwd, args[0], force); err != nil {
				return err
			}
			fmt.Printf("Removed worktree %s\n", args[0])
			return nil
		},
	}
	rmCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	rmCmd.Flags().BoolVar(&force, "force", false, "Force removal")

	cmd.AddCommand(lsCmd, createCmd, archiveCmd, rmCmd)
	return cmd
}

func newWorkflowCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workflow", Short: "Manage and execute YAML workflows"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List saved workflows",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListWorkflows(ctx)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, w := range list {
					fmt.Printf("%-14s %-24s steps=%d\n", w.ID, w.Name, len(w.Steps))
				}
			})
			return nil
		},
	}

	applyCmd := &cobra.Command{
		Use:   "apply <workflow.yaml>",
		Short: "Save or update a workflow from a YAML file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			wd, _ := os.Getwd()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: string(b), Cwd: wd})
			if err != nil {
				return err
			}
			printOutput(wf, func() { fmt.Printf("Saved workflow %s (%s)\n", wf.ID, wf.Name) })
			return nil
		},
	}

	var cwd string
	var inputs []string
	runCmd := &cobra.Command{
		Use:   "run <workflow-id>",
		Short: "Execute a saved workflow",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			vars, err := parseInputs(inputs)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			run, err := cl.RunWorkflow(ctx, args[0], cwd, vars)
			if err != nil {
				return err
			}
			printOutput(run, func() { fmt.Printf("Started workflow run %s (%s)\n", run.ID, run.Status) })
			return nil
		},
	}
	runCmd.Flags().StringVar(&cwd, "cwd", "", "Working directory override")
	runCmd.Flags().StringArrayVar(&inputs, "input", nil, "Workflow input as key=value (repeatable)")

	runsCmd := &cobra.Command{
		Use:   "runs [workflow-id]",
		Short: "List workflow execution history",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wfID := ""
			if len(args) == 1 {
				wfID = args[0]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			runs, err := cl.ListWorkflowRuns(ctx, wfID, 20)
			if err != nil {
				return err
			}
			printOutput(runs, func() {
				for _, r := range runs {
					fmt.Printf("%-14s %-10s %-20s %s\n", r.ID, r.Status, r.Name, r.StartedAt.Format(time.RFC3339))
				}
			})
			return nil
		},
	}

	cmd.AddCommand(lsCmd, applyCmd, runCmd, runsCmd)
	cmd.AddCommand(workflowRunCommands()...)
	return cmd
}

func newTunnelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tunnel", Short: "Manage Cloudflare Tunnel and Tailscale Funnel"}

	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show tunnel status",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.TunnelStatus(ctx)
			if err != nil {
				return err
			}
			printOutput(list, func() {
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
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, err := cl.StartTunnel(ctx, args[0], target)
			if err != nil {
				return err
			}
			printOutput(st, func() { fmt.Printf("Tunnel %s running -> %s\n", st.Provider, st.PublicURL) })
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
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.StopTunnel(ctx, args[0]); err != nil {
				return err
			}
			fmt.Printf("Stopped tunnel %s\n", args[0])
			return nil
		},
	}
	cmd.AddCommand(startCmd, stopCmd)
	addTunnelExposureCmds(cmd)
	return cmd
}

func newSearchCmd() *cobra.Command {
	var file, workspaceID string
	var offset, limit int
	cmd := &cobra.Command{
		Use:   "search [query]",
		Short: "Search agent conversations by text, fields and touched files",
		Long:  "Search agent titles, messages, tool calls and touched files. Terms must all appear, \"quoted phrases\" match exactly and -term excludes. Fields narrow the search: in:title|messages|tools, provider:, model:, status:running|idle|error|attention, workspace:, project:, label:, archived:true|false|any, pinned:true, parent:<agentId>, file:<path or glob>, pr:true|false|<number>, after: and before: (ISO date, today, yesterday, 24h, 3d, 2w). --file lists the agents that changed a file instead, newest first.",
		Example: `  kaji search provider:claude "rate limit" after:3d
  kaji search --file src/server/auth.ts`,
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.Join(args, " ")
			if file == "" && strings.TrimSpace(query) == "" {
				return errors.New("give a query or --file")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if file != "" {
				res, err := cl.FindAgents(ctx, protocol.FindAgentsRequest{Path: file, WorkspaceID: workspaceID, Limit: limit})
				if err != nil {
					return err
				}
				printOutput(res, func() {
					if len(res.Rows) == 0 {
						fmt.Println("No agent changed a matching file.")
						return
					}
					for _, r := range res.Rows {
						fmt.Printf("%s  [%s #%d] %s  %s (%s)\n", r.Timestamp.Local().Format("2006-01-02 15:04"), r.AgentID, r.TurnSeq, r.AgentTitle, r.Path, r.Source)
					}
				})
				return nil
			}
			res, err := cl.SearchChats(ctx, protocol.SearchAgentsRequest{Query: query, WorkspaceID: workspaceID, Limit: limit, Offset: offset})
			if err != nil {
				return err
			}
			printOutput(res, func() {
				for _, w := range res.Warnings {
					fmt.Fprintln(os.Stderr, "warning:", w)
				}
				if len(res.Matches) == 0 {
					fmt.Println("No matches.")
					return
				}
				for _, m := range res.Matches {
					fmt.Printf("[%s #%d] %s (%s): %s\n", m.AgentID, m.Sequence, m.AgentTitle, m.MatchKind, m.Snippet)
				}
				if res.HasMore {
					fmt.Printf("More matches: --offset %d\n", offset+len(res.Matches))
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "List the agents that changed this file, directory or glob")
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Search only this workspace ID")
	cmd.Flags().IntVar(&offset, "offset", 0, "Skip this many matches")
	cmd.Flags().IntVar(&limit, "limit", 30, "Maximum matches")
	return cmd
}

func newProfileCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "profile", Short: "Manage reusable agent profiles"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List agent profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListProfiles(ctx)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, p := range list {
					fmt.Printf("%-18s %-10s %-12s %s\n", p.ID, p.Provider, p.Mode, p.Name)
				}
			})
			return nil
		},
	})
	return cmd
}

func newSkillCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Discover agent skills and install Kaji's bundled orchestration skills"}
	var cwd string
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List discovered skills",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListSkills(ctx, cwd)
			if err != nil {
				return err
			}
			printOutput(list, func() {
				for _, sk := range list {
					fmt.Printf("%-10s %-22s %s\n", sk.Source, sk.Name, sk.Description)
				}
			})
			return nil
		},
	}
	lsCmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
	cmd.AddCommand(lsCmd)
	cmd.AddCommand(skillInstallCommands()...)
	return cmd
}

func newSSHTunnelCmd() *cobra.Command {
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
			if localPort == 0 {
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					return fmt.Errorf("allocate local port: %w", err)
				}
				localPort = ln.Addr().(*net.TCPAddr).Port
				_ = ln.Close()
			}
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

			wsURL := fmt.Sprintf("ws://127.0.0.1:%d/ws", localPort)
			healthURL := fmt.Sprintf("http://127.0.0.1:%d/health", localPort)
			httpCli := &http.Client{Timeout: 1500 * time.Millisecond}

			ready := false
			for i := 0; i < 30; i++ {
				if ctx.Err() != nil {
					break
				}
				if resp, err := httpCli.Get(healthURL); err == nil {
					_ = resp.Body.Close()
					if resp.StatusCode == http.StatusOK {
						ready = true
						break
					}
				}
				time.Sleep(300 * time.Millisecond)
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
				cl, err := dialClient(rctx, client.EventHandlers{})
				if err == nil {
					if saved, err := cl.AddHubHost(rctx, protocol.ConnectedHost{Name: name, URL: wsURL}); err == nil {
						fmt.Printf("Registered in Hub Hosts as %q (%s)\n", saved.Name, saved.ID)
					}
					cl.Close()
				}
				cancel()
			}

			fmt.Println("Press Ctrl+C to close the SSH tunnel.")
			err = proc.Wait()
			if ctx.Err() != nil {
				return nil
			}
			return err
		},
	}
	cmd.Flags().IntVar(&remotePort, "remote-port", 6767, "Remote Kaji daemon port")
	cmd.Flags().IntVar(&localPort, "local-port", 0, "Local port to bind (0 = auto)")
	cmd.Flags().StringVarP(&identity, "identity", "i", "", "SSH identity private key file")
	cmd.Flags().BoolVar(&registerHost, "register", false, "Register forwarded URL into local daemon Hub Hosts")
	cmd.Flags().StringVar(&hostName, "name", "", "Optional display name when using --register")
	return cmd
}

func newPTYWorkerCmd() *cobra.Command {
	var opts terminal.WorkerOptions
	cmd := &cobra.Command{
		Use:    "_pty-worker",
		Short:  "Internal detached PTY worker process (survives daemon restarts)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return terminal.RunWorker(opts)
		},
	}
	cmd.Flags().StringVar(&opts.SocketPath, "socket", "", "Unix domain socket path")
	cmd.Flags().StringVar(&opts.MetaPath, "meta", "", "Terminal metadata JSON path")
	cmd.Flags().StringVar(&opts.Shell, "shell", "", "Shell executable")
	cmd.Flags().StringArrayVar(&opts.Args, "arg", nil, "Shell argument (repeatable)")
	cmd.Flags().StringVar(&opts.Cwd, "cwd", "", "Working directory")
	cmd.Flags().IntVar(&opts.Rows, "rows", 24, "Initial rows")
	cmd.Flags().IntVar(&opts.Cols, "cols", 80, "Initial cols")
	return cmd
}
