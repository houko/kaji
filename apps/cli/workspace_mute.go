//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// newWorkspaceMuteCmd mutes a workspace's notifications while it stays listed (Amp thread mute), for a while or until unmuted, or unmutes it.
func newWorkspaceMuteCmd() *cobra.Command {
	var forDur string
	var off bool
	cmd := &cobra.Command{
		Use:   "mute <workspace-id>",
		Short: "Mute a workspace's notifications until unmuted, for a while (--for 1h), or unmute it (--off)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			muted, until, err := muteFlags(forDur, off, time.Now())
			if err != nil {
				return err
			}
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cl.SetWorkspaceMute(ctx, protocol.WorkspaceMuteRequest{WorkspaceID: args[0], Muted: muted, Until: until})
				if err != nil {
					return err
				}
				printOutput(ws, func() { fmt.Printf("%-12s %s\n", ws.ID, describeMute(ws.Muted, ws.MutedUntil)) })
				return nil
			})
		},
	}
	muteFlagSet(cmd, &forDur, &off)
	return cmd
}

// newAgentMuteCmd mutes one agent's notifications, as newWorkspaceMuteCmd does a workspace's.
func newAgentMuteCmd() *cobra.Command {
	var forDur string
	var off bool
	cmd := &cobra.Command{
		Use:   "mute <agent-id>",
		Short: "Mute an agent's notifications until unmuted, for a while (--for 1h), or unmute it (--off)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			muted, until, err := muteFlags(forDur, off, time.Now())
			if err != nil {
				return err
			}
			return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := resolveAgent(ctx, cl, args[0])
				if err != nil {
					return err
				}
				a, err = cl.SetAgentMute(ctx, protocol.AgentMuteRequest{AgentID: a.ID, Muted: muted, Until: until})
				if err != nil {
					return err
				}
				printOutput(a, func() { fmt.Printf("%-12s %s\n", a.ID, describeMute(a.Muted, a.MutedUntil)) })
				return nil
			})
		},
	}
	muteFlagSet(cmd, &forDur, &off)
	return cmd
}

func muteFlagSet(cmd *cobra.Command, forDur *string, off *bool) {
	f := cmd.Flags()
	f.StringVar(forDur, "for", "", "Mute for a duration such as 1h or 90m instead of until unmuted")
	f.BoolVar(off, "off", false, "Unmute")
}

// muteFlags turns --for and --off into a mute request's state: muted until now+--for, muted indefinitely without flags, or unmuted with --off.
func muteFlags(forDur string, off bool, now time.Time) (bool, *time.Time, error) {
	forDur = strings.TrimSpace(forDur)
	switch {
	case off && forDur != "":
		return false, nil, errors.New("pass at most one of --for and --off")
	case off:
		return false, nil, nil
	case forDur == "":
		return true, nil, nil
	}
	d, err := time.ParseDuration(forDur)
	if err != nil || d <= 0 {
		return false, nil, fmt.Errorf("--for must be a positive duration such as 1h or 90m")
	}
	t := now.Add(d)
	return true, &t, nil
}

func describeMute(muted bool, until *time.Time) string {
	switch {
	case !muted:
		return "notifications on"
	case until == nil:
		return "muted"
	}
	return "muted until " + until.Local().Format("2006-01-02 15:04")
}

// newWorkspaceLabelCmd adds and removes a workspace's labels by name, creating the labels a new name needs (Amp thread labels).
func newWorkspaceLabelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "label", Short: "Add or remove a workspace's labels by name"}
	edit := func(use, short string, adding bool) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <workspace-id> <name...>",
			Short: short,
			Args:  cobra.MinimumNArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				req := protocol.WorkspaceLabelsEditRequest{WorkspaceID: args[0]}
				if adding {
					req.Add = args[1:]
				} else {
					req.Remove = args[1:]
				}
				return withClient(cliTimeout, func(ctx context.Context, cl *client.Client) error {
					res, err := cl.EditWorkspaceLabels(ctx, req)
					if err != nil {
						return err
					}
					printOutput(res, func() {
						for _, l := range res.Created {
							fmt.Printf("created label %s (%s)\n", l.Name, l.Color)
						}
						fmt.Printf("%-12s %s\n", res.Workspace.ID, strings.Join(res.Labels, ", "))
					})
					return nil
				})
			},
		}
	}
	cmd.AddCommand(
		edit("add", "Add labels; names are trimmed and lowercased, and a new name creates a label", true),
		edit("rm", "Remove labels", false),
	)
	return cmd
}
