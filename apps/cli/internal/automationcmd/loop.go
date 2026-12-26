//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewLoopCmd sends a session the same prompt again and again until the loop ends.
func NewLoopCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "loop", Short: "Send a session the same prompt again and again until a number of runs, a time or a condition"}
	cmd.AddCommand(newLoopStartCmd(), newLoopLsCmd(), newLoopStopCmd())
	return cmd
}

func requireLoops(cl *client.Client) error {
	if !cl.ServerInfo().Features.Loops {
		return errors.New("this daemon has no loops; update Kaji on the host")
	}
	return nil
}

func newLoopStartCmd() *cobra.Command {
	var session, every, lasts, until string
	var runs int
	c := &cobra.Command{
		Use:   "start <prompt>",
		Short: "Start a loop in a session; its first run starts at once",
		Example: `  kaji loop start "Check the deploy" --every 5m --until "the deploy is live"
  kaji loop start "Fix one more lint warning" --max-runs 20`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID, err := heartbeatSessionID(session)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("max-runs") && runs <= 0 {
				return errors.New("--max-runs must be a positive integer")
			}
			interval, err := protocol.ParseEveryDuration(every)
			if err != nil {
				return fmt.Errorf("--every: %w", err)
			}
			req := protocol.LoopStartRequest{SessionID: sessionID, Prompt: strings.Join(args, " "), EveryMs: interval.Milliseconds(), MaxRuns: runs, Until: until}
			if lasts != "" {
				d, err := protocol.ParseEveryDuration(lasts)
				if err != nil {
					return fmt.Errorf("--for: %w", err)
				}
				req.ForMs = d.Milliseconds()
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				if err := requireLoops(cl); err != nil {
					return err
				}
				sc, err := cl.StartLoop(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(sc, func() { fmt.Printf("Started loop %s (%s)\n", sc.ID, loopLabel(sc)) })
				return nil
			})
		},
	}
	cmdutil.SessionFlag(c, &session, "Session ID (default: $KAJI_SESSION_ID)")
	c.Flags().StringVar(&every, "every", protocol.FormatEveryDuration(protocol.DefaultLoopEvery), "Time between runs (e.g. 90s, 10m, 1h)")
	c.Flags().IntVar(&runs, "max-runs", 0, fmt.Sprintf("End the loop after this many runs (default %d without --for)", protocol.DefaultLoopRuns))
	c.Flags().StringVar(&lasts, "for", "", "End the loop after this duration (e.g. 2h)")
	c.Flags().StringVar(&until, "until", "", "End the loop once the session finds this condition to hold")
	return c
}

func newLoopLsCmd() *cobra.Command {
	var session string
	c := &cobra.Command{
		Use:   "ls",
		Short: "List the loops of a session",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID, err := heartbeatSessionID(session)
			if err != nil {
				return err
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListSchedules(ctx)
				if err != nil {
					return err
				}
				out := protocol.SessionLoops(list, sessionID)
				cmdutil.PrintOutput(out, func() {
					if len(out) == 0 {
						fmt.Println("No loops.")
						return
					}
					for _, sc := range out {
						fmt.Printf("%s  %s  %s\n", sc.ID, sc.Name, loopLabel(sc))
					}
				})
				return nil
			})
		},
	}
	cmdutil.SessionFlag(c, &session, "Session ID (default: $KAJI_SESSION_ID)")
	return c
}

func newLoopStopCmd() *cobra.Command {
	var session string
	c := &cobra.Command{
		Use:   "stop [id]",
		Short: "End a loop, or every loop of the session; a run that is under way finishes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := ""
			if len(args) == 0 {
				id, err := heartbeatSessionID(session)
				if err != nil {
					return err
				}
				sessionID = id
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				if err := requireLoops(cl); err != nil {
					return err
				}
				ids := args
				if len(ids) == 0 {
					list, err := cl.ListSchedules(ctx)
					if err != nil {
						return err
					}
					for _, sc := range protocol.SessionLoops(list, sessionID) {
						ids = append(ids, sc.ID)
					}
				}
				stopped := []protocol.Schedule{}
				for _, id := range ids {
					sc, err := cl.StopLoop(ctx, id)
					if err != nil {
						return err
					}
					stopped = append(stopped, sc)
				}
				cmdutil.PrintOutput(stopped, func() {
					if len(stopped) == 0 {
						fmt.Println("No loops.")
					}
					for _, sc := range stopped {
						fmt.Printf("Stopped loop %s after %s\n", sc.ID, runCount(sc.RunCount))
					}
				})
				return nil
			})
		},
	}
	cmdutil.SessionFlag(c, &session, "Session whose loops end when no ID is given (default: $KAJI_SESSION_ID)")
	return c
}

func runCount(n int) string {
	if n == 1 {
		return "1 run"
	}
	return fmt.Sprintf("%d runs", n)
}

// loopLabel is how a loop runs, how far it is and what ends it.
func loopLabel(sc protocol.Schedule) string {
	parts := []string{sc.CadenceLabel()}
	if sc.MaxRuns > 0 {
		parts = append(parts, fmt.Sprintf("run %d of %d", sc.RunCount, sc.MaxRuns))
	} else {
		parts = append(parts, runCount(sc.RunCount))
	}
	if sc.ExpiresAt != nil {
		parts = append(parts, "ends "+formatOptTime(sc.ExpiresAt))
	}
	if sc.Until != "" {
		parts = append(parts, "until "+sc.Until)
	}
	if sc.Paused {
		parts = append(parts, "paused")
	}
	return strings.Join(parts, ", ")
}
