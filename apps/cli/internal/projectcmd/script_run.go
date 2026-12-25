//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scriptWorkspace finds the workspace ID and directory a script command acts on. The daemon keeps scripts by workspace, or by directory for one that is no workspace, so a script started without the ID of the workspace that owns the directory would not show in the app. The ID is empty for a directory that is no workspace.
func scriptWorkspace(ctx context.Context, cl *client.Client, workspaceID, cwd string) (id, dir string, err error) {
	if workspaceID != "" {
		ws, err := cmdutil.FindWorkspace(ctx, cl, workspaceID)
		if err != nil {
			return "", "", err
		}
		if cwd != "" {
			dir, err = cmdutil.WorkingDir(cwd)
			return ws.ID, dir, err
		}
		return ws.ID, ws.Cwd, nil
	}
	if cwd == "" && cmdutil.FlagOn == "" {
		if ws, err := cmdutil.ResolveCurrentWorkspace(ctx, cl, ""); err == nil {
			return ws.ID, ws.Cwd, nil
		}
	}
	if dir, err = cmdutil.WorkingDir(cwd); err != nil {
		return "", "", err
	}
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return "", "", err
	}
	for _, w := range list {
		if w.Cwd != "" && filepath.Clean(w.Cwd) == filepath.Clean(dir) {
			return w.ID, dir, nil
		}
	}
	return "", dir, nil
}

// mainScriptID names the script that runs the project, for commands given no script; running limits it to the scripts that run now.
func mainScriptID(ctx context.Context, cl *client.Client, workspaceID, dir string, running bool) (string, error) {
	list, configErr, err := cl.ListScripts(ctx, workspaceID, dir)
	if err != nil {
		return "", err
	}
	if running {
		list = slices.DeleteFunc(list, func(s protocol.ScriptStatus) bool { return !s.Running })
		if len(list) == 0 {
			return "", errors.New("no script runs here")
		}
	}
	if st, ok := protocol.MainScript(list); ok {
		return st.ScriptID, nil
	}
	if configErr != "" {
		return "", errors.New(configErr)
	}
	return "", errors.New("no script runs this project; name one from kaji script ls")
}

// findScript reads one script's status. A broken kaji.yaml does not hide a script that still runs.
func findScript(ctx context.Context, cl *client.Client, workspaceID, dir, scriptID string) (protocol.ScriptStatus, error) {
	list, configErr, err := cl.ListScripts(ctx, workspaceID, dir)
	if err != nil {
		return protocol.ScriptStatus{}, err
	}
	for _, s := range list {
		if s.ScriptID == scriptID {
			return s, nil
		}
	}
	if configErr != "" {
		return protocol.ScriptStatus{}, errors.New(configErr)
	}
	return protocol.ScriptStatus{}, fmt.Errorf("script %q not found", scriptID)
}

func scriptState(s protocol.ScriptStatus) string {
	switch {
	case s.Running && s.Health != "":
		return fmt.Sprintf("running (pid=%d port=%d %s)", s.PID, s.Port, s.Health)
	case s.Running:
		return fmt.Sprintf("running (pid=%d port=%d)", s.PID, s.Port)
	case s.ExitCode != nil:
		return fmt.Sprintf("exited (%d)", *s.ExitCode)
	}
	return "stopped"
}

func newScriptStartCmd() *cobra.Command {
	var cwd, wsID string
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "start [script-id]",
		Short: "Start a workspace script (default: the one that runs the project)",
		Long:  "Start a script of kaji.yaml, or without an ID the one that runs the project: its first service, else the script run last, else one called run, dev or start. A script that already runs is restarted. With --wait the command returns once a service answers, or once any other script has ended, and fails when it does.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			limit := 20 * time.Second
			if wait {
				if timeout <= 0 {
					return errors.New("--timeout must be a positive duration such as 90s")
				}
				limit += timeout
			}
			return cmdutil.WithClient(limit, func(ctx context.Context, cl *client.Client) error {
				id, dir, err := scriptWorkspace(ctx, cl, wsID, cwd)
				if err != nil {
					return err
				}
				scriptID := ""
				if len(args) == 1 {
					scriptID = args[0]
				} else if scriptID, err = mainScriptID(ctx, cl, id, dir, false); err != nil {
					return err
				}
				st, err := cl.StartScript(ctx, id, dir, scriptID)
				if err != nil {
					return err
				}
				if !wait {
					cmdutil.PrintOutput(st, func() { fmt.Printf("Started %s (pid=%d)\n", st.Name, st.PID) })
					return nil
				}
				st, err = waitForScript(ctx, cl, dir, st, timeout)
				cmdutil.PrintOutput(st, func() {
					fmt.Print(st.OutputTail)
					if err == nil && st.Running {
						fmt.Printf("%s answers on port %d (pid=%d)\n", st.Name, st.Port, st.PID)
					}
				})
				return err
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&cwd, "cwd", "", "Workspace directory")
	cmdutil.NamedVar(f, &wsID, "workspace", "Workspace ID")
	f.BoolVar(&wait, "wait", false, "Wait until a service answers or another script ends, and print its output")
	f.DurationVar(&timeout, "timeout", 5*time.Minute, "With --wait, give up after this long; the script keeps running")
	return cmd
}

// waitForScript follows the run st until its service is healthy or its process has ended.
func waitForScript(ctx context.Context, cl *client.Client, dir string, st protocol.ScriptStatus, timeout time.Duration) (protocol.ScriptStatus, error) {
	deadline := time.Now().Add(timeout)
	for {
		cur, err := findScript(ctx, cl, st.WorkspaceID, dir, st.ScriptID)
		if err != nil {
			return st, err
		}
		if cur.StartedAt == nil || st.StartedAt == nil || !cur.StartedAt.Equal(*st.StartedAt) {
			return st, fmt.Errorf("script %q was started again by someone else", st.ScriptID)
		}
		st = cur
		switch {
		case !st.Running && st.ExitCode != nil && *st.ExitCode != 0:
			return st, fmt.Errorf("script %q exited with code %d", st.ScriptID, *st.ExitCode)
		case !st.Running && st.Service:
			return st, fmt.Errorf("service %q ended instead of staying up", st.ScriptID)
		case !st.Running, st.Service && st.Health == protocol.ScriptHealthHealthy:
			return st, nil
		case time.Now().After(deadline):
			return st, fmt.Errorf("script %q is still not done after %s; it keeps running", st.ScriptID, timeout)
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func newScriptLogsCmd() *cobra.Command {
	var cwd, wsID string
	cmd := &cobra.Command{
		Use:   "logs <script-id>",
		Short: "Print the latest output of a script's current or last run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				id, dir, err := scriptWorkspace(ctx, cl, wsID, cwd)
				if err != nil {
					return err
				}
				st, err := findScript(ctx, cl, id, dir, args[0])
				if err != nil {
					return err
				}
				if cmdutil.StructuredOutput() {
					cmdutil.PrintOutput(st, nil)
				} else {
					// The text is what was asked for, with --quiet too.
					fmt.Print(st.OutputTail)
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
	cmdutil.NamedVar(cmd.Flags(), &wsID, "workspace", "Workspace ID")
	return cmd
}

func newScriptRunningCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "running",
		Short: "List the scripts that run now, with their workspace or else their directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.RunningScripts {
					return errors.New("this daemon cannot list the scripts of every workspace; update it")
				}
				list, err := cl.RunningScripts(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, s := range list {
						started := "-"
						if s.StartedAt != nil {
							started = s.StartedAt.Format(time.RFC3339Nano)
						}
						rows[i] = []string{cmdutil.OrDash(cmdutil.FirstNonEmpty(s.WorkspaceID, s.Cwd)), s.ScriptID, scriptState(s), started, cmdutil.OneLine(s.Command, 60)}
					}
					cmdutil.PrintTable([]string{"WORKSPACE", "SCRIPT", "STATE", "STARTED AT", "COMMAND"}, rows)
				})
				return nil
			})
		},
	}
}
