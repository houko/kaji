//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewScriptCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "script", Short: "Manage workspace scripts and dev servers"}
	var cwd, wsID, startedAt string

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List workspace scripts",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			id, dir, err := scriptWorkspace(ctx, cl, wsID, cwd)
			if err != nil {
				return err
			}
			list, configErr, err := cl.ListScripts(ctx, id, dir)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				for _, s := range list {
					fmt.Printf("%-16s %-24s %s\n", s.ScriptID, scriptState(s), s.Command)
				}
			})
			if configErr != "" {
				return errors.New(configErr)
			}
			return nil
		},
	}
	lsCmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
	cmdutil.NamedVar(lsCmd.Flags(), &wsID, "workspace", "Workspace ID")

	stopCmd := &cobra.Command{
		Use:   "stop [script-id]",
		Short: "Stop a running workspace script (default: the one that runs the project)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			id, dir, err := scriptWorkspace(ctx, cl, wsID, cwd)
			if err != nil {
				return err
			}
			scriptID := ""
			if len(args) == 1 {
				scriptID = args[0]
			} else if scriptID, err = mainScriptID(ctx, cl, id, dir, true); err != nil {
				return err
			}
			if startedAt != "" {
				at, perr := time.Parse(time.RFC3339Nano, startedAt)
				if perr != nil {
					return fmt.Errorf("--started-at must be a start time as printed by kaji script running%s: %w", cmdutil.OnArg(), perr)
				}
				err = cl.StopScriptRun(ctx, protocol.ScriptStatus{WorkspaceID: id, Cwd: dir, ScriptID: scriptID, StartedAt: &at})
			} else {
				err = cl.StopScript(ctx, id, dir, scriptID)
			}
			if err != nil {
				return err
			}
			cmdutil.PrintDone("stopped", scriptID, "Stopped script "+scriptID)
			return nil
		},
	}
	stopCmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
	cmdutil.NamedVar(stopCmd.Flags(), &wsID, "workspace", "Workspace ID")
	stopCmd.Flags().StringVar(&startedAt, "started-at", "", "Stop only the run that started at this time, never one that replaced it")

	cmd.AddCommand(lsCmd, newScriptStartCmd(), stopCmd, newScriptLogsCmd(), newScriptRunningCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}
