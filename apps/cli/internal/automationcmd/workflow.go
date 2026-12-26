//go:build !js

package automationcmd

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewWorkflowCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workflow", Short: "Manage and execute YAML workflows"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List saved workflows",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListWorkflows(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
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
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: string(b), Cwd: wd})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(wf, func() { fmt.Printf("Saved workflow %s (%s)\n", wf.ID, wf.Name) })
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
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			vars, err := parseInputs(inputs)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			run, err := cl.RunWorkflow(ctx, args[0], cwd, vars)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(run, func() { fmt.Printf("Started workflow run %s (%s)\n", run.ID, run.Status) })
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
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			runs, err := cl.ListWorkflowRuns(ctx, wfID, 20)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(runs, func() {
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

func NewSkillCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Discover agent skills and install Kaji's own or those of a repository"}
	var cwd string
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List discovered skills",
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListSkills(ctx, cwd)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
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
	cmd.AddCommand(repositorySkillCommands()...)
	return cmd
}
