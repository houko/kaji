//go:build !js

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// parseInputs turns repeated key=value flags into workflow variables.
func parseInputs(pairs []string) (map[string]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("input %q must be key=value", p)
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

func withClient(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := dialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// workflowRunCommands adds run control (cancel, approve, show) and deletion to `kaji workflow`.
func workflowRunCommands() []*cobra.Command {
	cancelCmd := &cobra.Command{
		Use:   "cancel <run-id>",
		Short: "Cancel a running, gated, or queued workflow run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				if err := cl.CancelWorkflowRun(ctx, args[0]); err != nil {
					return err
				}
				printOutput(map[string]any{"runId": args[0], "canceled": true}, func() { fmt.Printf("Canceled workflow run %s\n", args[0]) })
				return nil
			})
		},
	}

	var choice, note string
	approveCmd := &cobra.Command{
		Use:   "approve <run-id>",
		Short: "Resolve a workflow run's pending gate",
		Long:  "Resolve a workflow run's pending gate. --choice takes a choice ID or label; it defaults to the gate's recommended choice, or its first choice.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				picked := strings.TrimSpace(choice)
				if picked == "" {
					run, err := findWorkflowRun(ctx, cl, args[0])
					if err != nil {
						return err
					}
					if run.PendingGate == nil {
						return fmt.Errorf("workflow run %s has no pending gate", args[0])
					}
					picked = run.PendingGate.Recommended
					if picked == "" && len(run.PendingGate.Choices) > 0 {
						picked = run.PendingGate.Choices[0]
					}
				}
				actor := os.Getenv("USER")
				if err := cl.ResolveWorkflowGateWithNote(ctx, args[0], picked, note, actor); err != nil {
					return err
				}
				printOutput(map[string]any{"runId": args[0], "choice": picked}, func() { fmt.Printf("Resolved gate on %s with %q\n", args[0], picked) })
				return nil
			})
		},
	}
	approveCmd.Flags().StringVar(&choice, "choice", "", "Gate choice ID or label")
	approveCmd.Flags().StringVar(&note, "note", "", "Note recorded with the decision (${{ gate.note }})")

	showCmd := &cobra.Command{
		Use:   "show <run-id>",
		Short: "Show a workflow run's state, attempts, and outputs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				run, err := findWorkflowRun(ctx, cl, args[0])
				if err != nil {
					return err
				}
				printOutput(run, func() {
					fmt.Printf("%s  %s  %s\n", run.ID, run.Name, run.Status)
					if run.CurrentState != "" {
						fmt.Printf("state: %s\n", run.CurrentState)
					}
					if run.SubjectKey != "" {
						fmt.Printf("subject: %s\n", run.SubjectKey)
					}
					for _, st := range run.Steps {
						label := st.StepID
						if st.Attempt > 1 {
							label = fmt.Sprintf("%s#%d", st.StepID, st.Attempt)
						}
						line := fmt.Sprintf("  %-18s %-10s %-9s", label, st.Kind, st.Status)
						if st.Outcome != "" {
							line += " -> " + st.Outcome
						}
						fmt.Println(line)
					}
					if g := run.PendingGate; g != nil {
						fmt.Printf("gate: %s [%s]\n", g.Prompt, strings.Join(g.Choices, ", "))
					}
					if run.TerminalReason != "" {
						fmt.Printf("reason: %s\n", run.TerminalReason)
					}
					if run.Error != "" && run.Error != run.TerminalReason {
						fmt.Printf("error: %s\n", run.Error)
					}
					for k, v := range run.Outputs {
						fmt.Printf("output %s: %v\n", k, v)
					}
				})
				return nil
			})
		},
	}

	deleteCmd := &cobra.Command{
		Use:   "delete <workflow-id>",
		Short: "Delete a saved workflow",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeleteWorkflow(ctx, args[0]); err != nil {
					return err
				}
				printOutput(map[string]any{"id": args[0], "deleted": true}, func() { fmt.Printf("Deleted workflow %s\n", args[0]) })
				return nil
			})
		},
	}
	return []*cobra.Command{cancelCmd, approveCmd, showCmd, deleteCmd}
}

func findWorkflowRun(ctx context.Context, cl *client.Client, runID string) (protocol.WorkflowRun, error) {
	runs, err := cl.ListWorkflowRuns(ctx, "", 200)
	if err != nil {
		return protocol.WorkflowRun{}, err
	}
	for _, r := range runs {
		if r.ID == runID {
			return r, nil
		}
	}
	return protocol.WorkflowRun{}, fmt.Errorf("workflow run %q not found", runID)
}

// skillInstallCommands adds the bundled orchestration skill installer to `kaji skill`.
func skillInstallCommands() []*cobra.Command {
	printSnapshot := func(snap protocol.AgentSkillsSnapshot) {
		printOutput(snap, func() {
			sel := snap.Selection.Mode
			if sel == protocol.SkillSelectionCustom {
				sel = "custom: " + strings.Join(snap.Selection.Skills, ", ")
			}
			fmt.Printf("state: %s  selection: %s\n", snap.State, sel)
			installed := map[string]bool{}
			for _, n := range snap.Installed {
				installed[n] = true
			}
			pending := map[string]string{}
			for _, op := range snap.Ops {
				pending[op.Name] = op.Kind
			}
			for _, sk := range snap.Catalog {
				mark := "-"
				if installed[sk.Name] {
					mark = "installed"
				}
				if op := pending[sk.Name]; op != "" {
					mark += " (" + op + " pending)"
				}
				fmt.Printf("  %-16s %-26s %s\n", sk.Name, mark, sk.Description)
			}
			fmt.Printf("dirs: %s\n", strings.Join(snap.InstallDirs, ", "))
		})
	}

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show bundled orchestration skills and where they are installed",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(15*time.Second, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.AgentSkillsStatus(ctx)
				if err != nil {
					return err
				}
				printSnapshot(snap)
				return nil
			})
		},
	}

	var only []string
	var yes bool
	installCmd := &cobra.Command{
		Use:   "install [skill...]",
		Short: "Install bundled orchestration skills into provider skill directories",
		Long:  "Install bundled orchestration skills into ~/.agents/skills, ~/.claude/skills, and ~/.gemini/config/skills. With skill names, the selection becomes exactly those skills; without, every bundled skill is selected. Removing a previously installed skill requires --yes.",
		RunE: func(cmd *cobra.Command, args []string) error {
			names := append(append([]string{}, only...), args...)
			sel := protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}
			if len(names) > 0 {
				sel = protocol.AgentSkillSelection{Mode: protocol.SkillSelectionCustom, Skills: names}
			}
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.SaveAgentSkillSelection(ctx, sel, nil)
				if err != nil {
					return err
				}
				if snap.ConfirmationRequired != nil {
					if !yes {
						return fmt.Errorf("this would delete installed skills %s; rerun with --yes to confirm", strings.Join(snap.ConfirmationRequired.Removals, ", "))
					}
					snap, err = cl.SaveAgentSkillSelection(ctx, sel, snap.ConfirmationRequired.Removals)
					if err != nil {
						return err
					}
				}
				printSnapshot(snap)
				return nil
			})
		},
	}
	installCmd.Flags().StringSliceVar(&only, "skills", nil, "Comma-separated skills to select (default: all)")
	installCmd.Flags().BoolVarP(&yes, "yes", "y", false, "Confirm deleting skills dropped from the selection")

	updateCmd := &cobra.Command{
		Use:   "update",
		Short: "Install missing selected skills and refresh outdated ones",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.ReconcileAgentSkills(ctx)
				if err != nil {
					return err
				}
				printSnapshot(snap)
				return nil
			})
		},
	}

	uninstallCmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove every bundled orchestration skill from provider skill directories",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.UninstallAgentSkills(ctx)
				if err != nil {
					return err
				}
				printSnapshot(snap)
				return nil
			})
		},
	}
	return []*cobra.Command{statusCmd, installCmd, updateCmd, uninstallCmd}
}
