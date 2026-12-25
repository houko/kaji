//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewLockCmd takes, gives up and lists the locks with which agents take turns on a repository or a shared resource.
func NewLockCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "lock", Short: "Let agents take turns on a repository, a device or another shared resource"}
	cmd.AddCommand(newLockLsCmd(), newLockAcquireCmd(), newLockReleaseCmd())
	return cmd
}

// lockRequest names the resource given, or the repository of --cwd or the current folder.
func lockRequest(args []string, cwd string) (protocol.AgentLockRequest, error) {
	if len(args) > 0 {
		if strings.TrimSpace(args[0]) == "" {
			return protocol.AgentLockRequest{}, errors.New("the resource name is empty")
		}
		return protocol.AgentLockRequest{Resource: args[0]}, nil
	}
	dir, err := cmdutil.WorkingDir(cwd)
	return protocol.AgentLockRequest{Cwd: dir}, err
}

func lockAgentLabel(c protocol.AgentLockClaim) string {
	if c.Title == "" {
		return c.AgentID
	}
	return fmt.Sprintf("%s (%s)", c.Title, c.AgentID)
}

func newLockLsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List held locks and the agents waiting for them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListAgentLocks(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, l := range list {
						waiting := make([]string, len(l.Queue))
						for j, c := range l.Queue {
							waiting[j] = lockAgentLabel(c)
						}
						rows[i] = []string{l.Name, lockAgentLabel(l.Holder), time.Since(l.Holder.Since).Round(time.Second).String(), cmdutil.OrDash(l.Holder.Reason), cmdutil.OrDash(strings.Join(waiting, ", "))}
					}
					cmdutil.PrintTable([]string{"LOCK", "HOLDER", "HELD FOR", "REASON", "WAITING"}, rows)
				})
				return nil
			})
		},
	}
}

func newLockAcquireCmd() *cobra.Command {
	var agentID, cwd, reason string
	var noWait bool
	cmd := &cobra.Command{
		Use:   "acquire [resource]",
		Short: "Take a lock for an agent, or join its queue",
		Long:  "Take the lock on a named resource, or on the repository of the current folder, for the calling agent. The command never blocks. When another agent holds the lock it joins the queue and fails, so that a command chained after it does not run without the lock; the agent gets a message once the lock is its own.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := lockRequest(args, cwd)
			if err != nil {
				return err
			}
			if req.AgentID, err = heartbeatAgentID(agentID); err != nil {
				return err
			}
			req.Reason, req.NoWait = reason, noWait
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.AcquireAgentLock(ctx, req)
				if err != nil {
					return err
				}
				var held []string
				if res.Acquired {
					held = []string{res.Lock.Name}
				}
				cmdutil.PrintOutputIDs(res, held, func() { fmt.Println(res.Guidance) })
				if res.Acquired {
					return nil
				}
				if res.Position > 0 {
					return fmt.Errorf("%s is held by %s; number %d in the queue", res.Lock.Name, lockAgentLabel(res.Lock.Holder), res.Position)
				}
				return fmt.Errorf("%s is held by %s", res.Lock.Name, lockAgentLabel(res.Lock.Holder))
			})
		},
	}
	cmd.Flags().StringVar(&agentID, "agent", "", "Agent that takes the lock (default: $KAJI_AGENT_ID)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Folder in the repository to lock (default: the current folder)")
	cmd.Flags().StringVar(&reason, "reason", "", "What the lock is needed for")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Do not join the queue when another agent holds the lock")
	return cmd
}

func newLockReleaseCmd() *cobra.Command {
	var agentID, cwd string
	var force bool
	cmd := &cobra.Command{
		Use:   "release [resource]",
		Short: "Give up an agent's lock or its place in the queue",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := lockRequest(args, cwd)
			if err != nil {
				return err
			}
			if !force {
				if req.AgentID, err = heartbeatAgentID(agentID); err != nil {
					return fmt.Errorf("%w; --force takes the lock from whoever holds it", err)
				}
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ReleaseAgentLock(ctx, req)
				if err != nil {
					return err
				}
				var released []string
				if res.Released {
					released = []string{res.Name}
				}
				cmdutil.PrintOutputIDs(res, released, func() {
					switch {
					case !res.Released:
						fmt.Printf("There was no lock on %s to release\n", res.Name)
					case res.Next != nil:
						fmt.Printf("Released; %s is held by %s\n", res.Name, lockAgentLabel(*res.Next))
					default:
						fmt.Printf("Released %s\n", res.Name)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&agentID, "agent", "", "Agent that gives up the lock (default: $KAJI_AGENT_ID)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Folder in the repository (default: the current folder)")
	cmd.Flags().BoolVar(&force, "force", false, "Take the lock from whoever holds it and tell that agent")
	cmd.MarkFlagsMutuallyExclusive("agent", "force")
	return cmd
}
