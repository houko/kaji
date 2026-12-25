//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

func NewScriptCmd() *cobra.Command {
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
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, configErr, err := cl.ListScripts(ctx, wsID, cwd)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				for _, s := range list {
					state := "stopped"
					if s.Running {
						state = fmt.Sprintf("running (pid=%d port=%d)", s.PID, s.Port)
					}
					fmt.Printf("%-16s %-24s %s\n", s.ScriptID, state, s.Command)
				}
			})
			if configErr != "" {
				return errors.New(configErr)
			}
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
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, err := cl.StartScript(ctx, wsID, cwd, args[0])
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() { fmt.Printf("Started %s (pid=%d)\n", st.Name, st.PID) })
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
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.StopScript(ctx, wsID, args[0]); err != nil {
				return err
			}
			cmdutil.PrintDone("stopped", args[0], "Stopped script "+args[0])
			return nil
		},
	}
	stopCmd.Flags().StringVar(&wsID, "workspace", "", "Workspace ID")

	cmd.AddCommand(lsCmd, startCmd, stopCmd)
	return cmd
}
