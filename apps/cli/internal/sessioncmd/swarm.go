//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewSwarmCmd shows what the swarms of the daemon do and why their tasks wait.
func NewSwarmCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "swarm", Short: "See what swarms of parallel sessions do and why their tasks wait"}
	cmd.AddCommand(newSwarmStatusCmd(), newSwarmEventsCmd())
	return cmd
}

func withSwarmClient(fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		if info := cl.ServerInfo(); !info.Features.SwarmStatus {
			return fmt.Errorf("the daemon %s is too old for this; update it first", info.Version)
		}
		return fn(ctx, cl)
	})
}

func newSwarmStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "List the swarms at work with the state of every task",
		Long:  "List the swarms at work, oldest first, with the state of every task. A task without a host is on the daemon's own computer or has none yet. A swarm is gone from the list once its results are out; kaji swarm events still has its log.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withSwarmClient(func(ctx context.Context, cl *client.Client) error {
				swarms, err := cl.SwarmStatus(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(swarms, func() { printSwarms(swarms, time.Now()) })
				return nil
			})
		},
	}
}

func printSwarms(swarms []protocol.SwarmInfo, now time.Time) {
	if len(swarms) == 0 {
		fmt.Println("No swarm is at work.")
		return
	}
	for i, sw := range swarms {
		if i > 0 {
			fmt.Println()
		}
		count := map[string]int{}
		rows := make([][]string, len(sw.Tasks))
		for j, t := range sw.Tasks {
			count[t.State]++
			rows[j] = []string{t.State, cmdutil.OrDash(cmdutil.OneLine(t.Title, 60)), cmdutil.OrDash(t.Host), cmdutil.OrDash(t.SessionID), strconv.Itoa(t.Priority), strconv.Itoa(t.Retries), cmdutil.OrDash(swarmTaskReason(t, now))}
		}
		limit := ""
		if sw.MaxWorkers > 0 {
			limit = fmt.Sprintf(", at most %d at once", sw.MaxWorkers)
		}
		fmt.Printf("Swarm %s of session %s: %d waiting, %d running, %d done%s\n", sw.ID, sw.CallerSessionID, count[protocol.SwarmStateWaiting], count[protocol.SwarmStateRunning], count[protocol.SwarmStateDone], limit)
		b := sw.Budget
		fmt.Printf("Budget: $%.2f of $%.2f, %.0f of %d min\n", b.CostUSD, b.MaxCostUSD, b.Minutes, b.MaxMinutes)
		if b.Stop != nil {
			fmt.Println(b.Stop.Text() + ".")
		}
		cmdutil.PrintTable([]string{"STATE", "TASK", "HOST", "SESSION", "PRIORITY", "RETRIES", "REASON"}, rows)
	}
}

// swarmTaskReason says why a task waits and, while its worker pauses after a failure, when it goes on.
func swarmTaskReason(t protocol.SwarmTaskState, now time.Time) string {
	reason := cmdutil.OneLine(t.Reason, 120)
	if t.NotBefore == nil || !t.NotBefore.After(now) {
		return reason
	}
	next := fmt.Sprintf("next try at %s (in %s)", t.NotBefore.Local().Format("15:04:05"), t.NotBefore.Sub(now).Round(time.Second))
	if reason == "" {
		return next
	}
	return strings.TrimSuffix(reason, ".") + "; " + next
}

func newSwarmEventsCmd() *cobra.Command {
	var swarmID, sessionID string
	var limit int
	cmd := &cobra.Command{
		Use:   "events",
		Short: "Print the log of what happened to the tasks of swarms",
		Long:  "Print what happened to the tasks of swarms, the newest event last. The log also has swarms that are over. An event without a host was on the daemon's own computer or before the task had one.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return errors.New("--limit must be at least 1")
			}
			return withSwarmClient(func(ctx context.Context, cl *client.Client) error {
				req := protocol.SwarmEventsRequest{SwarmID: strings.TrimSpace(swarmID)}
				var unknown error
				if cmd.Flags().Changed("session") {
					snap, err := cmdutil.ResolveSession(ctx, cl, sessionID)
					// The log outlives sessions, so a deleted one can still be named by its ID.
					if req.CallerSessionID, unknown = snap.ID, err; err != nil {
						if req.CallerSessionID = strings.TrimSpace(sessionID); req.CallerSessionID == "" {
							return err
						}
					}
				}
				events, err := lastSwarmEvents(ctx, cl, req, limit)
				if err != nil {
					return err
				}
				if len(events) == 0 && unknown != nil {
					return unknown
				}
				cmdutil.PrintOutput(events, func() { printSwarmEvents(events) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&swarmID, "swarm", "", "Only this swarm")
	cmdutil.SessionFlag(cmd, &sessionID, "Only swarms that this session started")
	cmd.Flags().IntVar(&limit, "limit", 100, "Number of events, counted from the newest")
	return cmd
}

// lastSwarmEvents reads the newest limit events, oldest first, over as many pages as the daemon makes of them.
func lastSwarmEvents(ctx context.Context, cl *client.Client, req protocol.SwarmEventsRequest, limit int) ([]protocol.SwarmEvent, error) {
	var events []protocol.SwarmEvent
	for len(events) < limit {
		req.Limit = limit - len(events)
		page, err := cl.SwarmEvents(ctx, req)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		events = append(events, page...)
		req.Before = page[len(page)-1].ID
	}
	slices.Reverse(events)
	return events, nil
}

func printSwarmEvents(events []protocol.SwarmEvent) {
	if len(events) == 0 {
		fmt.Println("No swarm events.")
		return
	}
	rows := make([][]string, len(events))
	for i, e := range events {
		rows[i] = []string{e.At.Local().Format("2006-01-02 15:04:05"), string(e.Kind), e.SwarmID, cmdutil.OrDash(cmdutil.OneLine(e.Title, 60)), cmdutil.OrDash(e.Host), cmdutil.OrDash(e.SessionID), cmdutil.OrDash(cmdutil.OneLine(e.Detail, 160))}
	}
	cmdutil.PrintTable([]string{"TIME", "EVENT", "SWARM", "TASK", "HOST", "SESSION", "DETAIL"}, rows)
}
