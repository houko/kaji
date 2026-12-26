//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// heartbeatSessionID resolves the session a heartbeat targets: --session, else KAJI_SESSION_ID of the calling session.
func heartbeatSessionID(flagSession string) (string, error) {
	if id := strings.TrimSpace(flagSession); id != "" {
		return id, nil
	}
	if id := strings.TrimSpace(os.Getenv("KAJI_SESSION_ID")); id != "" {
		return id, nil
	}
	return "", errors.New("--session is required outside a Kaji session (KAJI_SESSION_ID is not set)")
}

func requireOwnedHeartbeat(ctx context.Context, cl *client.Client, id, sessionID string) (protocol.Schedule, error) {
	sc, err := findSchedule(ctx, cl, id)
	if err != nil {
		return sc, err
	}
	if !sc.TargetsSession() || sc.TargetSessionID != sessionID {
		return sc, fmt.Errorf("heartbeat %s does not belong to session %s", id, sessionID)
	}
	return sc, nil
}

func NewHeartbeatCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "heartbeat", Short: "Manage recurring prompts sent to an existing session"}

	var cadence scheduleCadenceFlags
	var sessionFlag, name, expiresIn string
	var maxRuns int
	createCmd := &cobra.Command{
		Use:   "create <prompt>",
		Short: "Create a heartbeat that re-prompts a session on a cadence",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID, err := heartbeatSessionID(sessionFlag)
			if err != nil {
				return err
			}
			if name == "" {
				name = "Heartbeat"
			}
			sc := protocol.Schedule{Name: name, Prompt: strings.Join(args, " "), TargetSessionID: sessionID}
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
				if err := requireScheduleOnce(cl, sc); err != nil {
					return err
				}
				saved, err := cl.CreateSchedule(ctx, sc)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Printf("Created heartbeat %s (%s)\n", saved.ID, saved.CadenceLabel()) })
				return nil
			})
		},
	}
	cadence.register(createCmd)
	cmdutil.SessionFlag(createCmd, &sessionFlag, "Target session ID (default: $KAJI_SESSION_ID)")
	createCmd.Flags().StringVar(&name, "name", "", "Heartbeat name")
	createCmd.Flags().IntVar(&maxRuns, "max-runs", 0, "Complete the heartbeat after this many runs")
	createCmd.Flags().StringVar(&expiresIn, "expires-in", "", "Complete the heartbeat after this duration (e.g. 2h)")

	var updCadence scheduleCadenceFlags
	var updSession string
	updateCmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Change a heartbeat's cadence",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID, err := heartbeatSessionID(updSession)
			if err != nil {
				return err
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				sc, err := requireOwnedHeartbeat(ctx, cl, args[0], sessionID)
				if err != nil {
					return err
				}
				if err := updCadence.apply(&sc, true); err != nil {
					return err
				}
				if err := requireScheduleOnce(cl, sc); err != nil {
					return err
				}
				saved, err := cl.UpdateSchedule(ctx, sc)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Printf("Updated heartbeat %s (%s)\n", saved.ID, saved.CadenceLabel()) })
				return nil
			})
		},
	}
	updCadence.register(updateCmd)
	cmdutil.SessionFlag(updateCmd, &updSession, "Owning session ID (default: $KAJI_SESSION_ID)")

	var lsSession string
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List heartbeats",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListSchedules(ctx)
				if err != nil {
					return err
				}
				filter := strings.TrimSpace(lsSession)
				if filter == "" {
					filter = strings.TrimSpace(os.Getenv("KAJI_SESSION_ID"))
				}
				var out []protocol.Schedule
				for _, s := range list {
					if s.TargetsSession() && (filter == "" || s.TargetSessionID == filter) {
						out = append(out, s)
					}
				}
				cmdutil.PrintOutput(out, func() {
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
	cmdutil.SessionFlag(lsCmd, &lsSession, "Only heartbeats for this session (default: $KAJI_SESSION_ID when set)")

	var delSession string
	delCmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a heartbeat",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID, err := heartbeatSessionID(delSession)
			if err != nil {
				return err
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				if _, err := requireOwnedHeartbeat(ctx, cl, args[0], sessionID); err != nil {
					return err
				}
				if err := cl.DeleteSchedule(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintDone("deleted", args[0], "Deleted heartbeat "+args[0])
				return nil
			})
		},
	}
	cmdutil.SessionFlag(delCmd, &delSession, "Owning session ID (default: $KAJI_SESSION_ID)")

	cmd.AddCommand(createCmd, updateCmd, lsCmd, delCmd)
	return cmd
}
