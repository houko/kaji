//go:build !js

package daemoncmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewClusterCmd manages the daemons behind a host's load balancer, on this computer or on the one --host names.
func NewClusterCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cluster",
		Short: "Show and roll the daemons behind this host's load balancer",
		Long:  "A standalone daemon on macOS or Linux runs behind a load balancer. Clients and workers only talk to the load balancer, and it decides which daemon each of them gets. To roll in a new version, it starts the new daemon beside the old one, checks it, sends everything there and lets the old one drain. These commands show the daemons and control that.",
	}
	var timeout time.Duration
	var yes bool
	action := func(use, short string, args cobra.PositionalArgs, aliases []string, run func(ctx context.Context, args []string) error) *cobra.Command {
		c := &cobra.Command{Use: use, Aliases: aliases, Short: short, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			return run(ctx, args)
		}}
		c.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "How long to wait for the outcome")
		return c
	}
	drain := action("drain <pid>", "Move all work from the active daemon to a fresh one, or end the scripts of a draining one so that it leaves", cobra.ExactArgs(1), nil, func(ctx context.Context, args []string) error {
		pid, err := strconv.Atoi(args[0])
		if err != nil {
			return fmt.Errorf("%q is not a PID; `kaji cluster ls` lists them", args[0])
		}
		before, err := clusterStatus(ctx)
		if err != nil {
			return err
		}
		var target *protocol.ClusterMember
		for i := range before.Members {
			if before.Members[i].PID == pid {
				target = &before.Members[i]
			}
		}
		switch {
		case target == nil:
			return fmt.Errorf("no daemon with PID %d; `kaji cluster ls` lists them", pid)
		case target.State != protocol.ClusterDraining:
			return runRollout(ctx, before, protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: pid})
		case !yes && !cmdutil.Confirm(fmt.Sprintf("This stops %d running script(s) of the daemon with PID %d. Go on?", target.Scripts, pid)):
			return errors.New("nothing was changed")
		}
		if err := sendClusterAction(ctx, protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: pid}); err != nil {
			return err
		}
		cmdutil.PrintDone("drained", args[0], fmt.Sprintf("The scripts of the daemon with PID %d ended, and it leaves.", pid))
		return nil
	})
	rollback := action("rollback", "Go back to the previous version, and skip the current one in auto-update", cobra.NoArgs, nil, func(ctx context.Context, _ []string) error {
		before, err := clusterStatus(ctx)
		if err != nil {
			return err
		}
		if before.Previous == "" {
			return errors.New("there is no previous version to roll back to")
		}
		if !yes && !cmdutil.Confirm(fmt.Sprintf("Roll back to %s? Auto-update skips the current version then.", before.Previous)) {
			return errors.New("nothing was changed")
		}
		return runRollout(ctx, before, protocol.ClusterActionRequest{Action: protocol.ClusterRollBack})
	})
	for _, c := range []*cobra.Command{drain, rollback} {
		c.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation")
	}
	cmd.AddCommand(
		&cobra.Command{Use: "ls", Aliases: []string{"list", "status"}, Short: "List the daemons, their work and the last rollout", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), cmdutil.RequestTimeout)
			defer cancel()
			st, err := clusterStatus(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() {
				rows := make([][]string, 0, len(st.Members))
				for _, m := range st.Members {
					newWork := "-"
					if m.State == protocol.ClusterActive {
						newWork = "yes"
						if st.BalancerPID != 0 {
							fmt.Printf("The load balancer (PID %d) sends all clients, workers and new work to PID %d.\n\n", st.BalancerPID, m.PID)
						}
					}
					rows = append(rows, []string{strconv.Itoa(m.PID), m.Version, m.State, newWork, time.Since(m.StartedAt).Round(time.Second).String(),
						strconv.Itoa(m.Workers), strconv.Itoa(m.RunningSessions), strconv.Itoa(m.Terminals), strconv.Itoa(m.Scripts)})
				}
				cmdutil.PrintTable([]string{"PID", "VERSION", "STATE", "NEW WORK", "UPTIME", "WORKERS", "SESSIONS", "TERMINALS", "SCRIPTS"}, rows)
				if st.BalancerPID == 0 {
					fmt.Println("\nThis daemon runs without a load balancer, so it cannot be rolled from here.")
				}
				for _, line := range clusterNotes(st) {
					fmt.Println(line)
				}
			})
			return nil
		}},
		newClusterLoadCmd(),
		action("roll", "Look for a newer release now and roll it in", cobra.NoArgs, []string{"update"}, func(ctx context.Context, _ []string) error {
			before, err := clusterStatus(ctx)
			if err != nil {
				return err
			}
			return runRollout(ctx, before, protocol.ClusterActionRequest{Action: protocol.ClusterUpdate})
		}),
		drain, rollback,
	)
	return cmd
}

func withCluster(ctx context.Context, fn func(cl *client.Client) error) error {
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return fmt.Errorf("daemon unreachable (%w)", err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.Cluster {
		return fmt.Errorf("the daemon %s is too old for this; update it first", cl.ServerInfo().Version)
	}
	return fn(cl)
}

func clusterStatus(ctx context.Context) (st protocol.ClusterStatus, err error) {
	err = withCluster(ctx, func(cl *client.Client) error {
		st, err = cl.ClusterStatus(ctx)
		return err
	})
	return st, err
}

func sendClusterAction(ctx context.Context, req protocol.ClusterActionRequest) error {
	return withCluster(ctx, func(cl *client.Client) error { return cl.ClusterAction(ctx, req) })
}

// runRollout starts an action that replaces the active daemon and waits for its outcome, across the change of daemons.
func runRollout(ctx context.Context, before protocol.ClusterStatus, req protocol.ClusterActionRequest) error {
	if err := sendClusterAction(ctx, req); err != nil {
		return err
	}
	for {
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		st, err := clusterStatus(attempt)
		cancel()
		if err == nil {
			if text, done, err := rolloutOutcome(before, st, req.Action); done {
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"action": req.Action, "rollout": st.Rollout, "update": st.Update}, func() { fmt.Println(text) })
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("the outcome is not known yet; `kaji cluster ls` shows it")
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// rolloutOutcome tells how the action started after before ended, once it has.
func rolloutOutcome(before, now protocol.ClusterStatus, action string) (text string, done bool, err error) {
	if r := now.Rollout; r != nil && (before.Rollout == nil || !r.StartedAt.Equal(before.Rollout.StartedAt)) {
		switch r.State {
		case protocol.RolloutDone:
			if r.From == r.To {
				return fmt.Sprintf("A fresh daemon %s took over.", r.To), true, nil
			}
			return fmt.Sprintf("%s took over from %s.", r.To, r.From), true, nil
		case protocol.RolloutWaiting:
			return fmt.Sprintf("%s waits, because the daemon is %s. It rolls in by itself.", r.To, r.Error), true, nil
		case protocol.RolloutFailed:
			return "", true, errors.New(r.Error)
		}
		return "", false, nil
	}
	if action != protocol.ClusterUpdate || now.Update == nil {
		return "", false, nil
	}
	switch now.Update.State {
	case protocol.AutoUpdateCurrent:
		return fmt.Sprintf("%s is the newest release.", now.Update.Latest), true, nil
	case protocol.AutoUpdateError, protocol.AutoUpdateFailed, protocol.AutoUpdatePinned:
		return "", true, errors.New(now.Update.Detail)
	}
	return "", false, nil
}

// clusterNotes says in a line each what the last rollout, auto-update and the previous version are.
func clusterNotes(st protocol.ClusterStatus) []string {
	var out []string
	if r := st.Rollout; r != nil {
		line := fmt.Sprintf("Rollout:  %s, %s → %s, %s", r.Action, r.From, r.To, r.State)
		if r.Error != "" {
			line += " (" + strings.TrimSpace(r.Error) + ")"
		}
		out = append(out, line)
	}
	if up := st.Update; up != nil {
		line := "Updates:  " + up.State
		if up.State == "" {
			line += "first check soon"
		}
		if up.Latest != "" {
			line += ", newest release " + up.Latest
		}
		if up.Detail != "" {
			line += " (" + strings.TrimSpace(up.Detail) + ")"
		}
		out = append(out, line)
	}
	if st.Previous != "" {
		out = append(out, "Previous: "+st.Previous+" (`kaji cluster rollback`)")
	}
	return out
}

// printCluster shows the cluster part of a daemon status reply.
func printCluster(rpc any) {
	reply, _ := rpc.(map[string]any)
	data, err := json.Marshal(reply["cluster"])
	var st protocol.ClusterStatus
	if err != nil || json.Unmarshal(data, &st) != nil {
		return
	}
	for _, m := range st.Members {
		if m.State != protocol.ClusterActive {
			fmt.Printf("Member:   PID %d, %s, %s\n", m.PID, m.Version, m.State)
		}
	}
	for _, line := range clusterNotes(st) {
		fmt.Println(line)
	}
}
