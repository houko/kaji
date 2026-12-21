//go:build !js

package projectcmd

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

// newWorkspaceSnoozeCmd snoozes a workspace out of the inbox until a time or until woken, or wakes it (Cindy task inbox snooze).
func newWorkspaceSnoozeCmd() *cobra.Command {
	var until string
	var indefinite, clear bool
	cmd := &cobra.Command{
		Use:   "snooze <workspace-id>",
		Short: "Snooze a workspace until a time (--until 2h or an RFC 3339 time), until woken (--indefinite), or wake it (--clear)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := snoozeRequest(args[0], until, indefinite, clear, time.Now())
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cl.SetWorkspaceSnooze(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(ws, func() { fmt.Printf("%-12s %s\n", ws.ID, describeSnooze(ws.SnoozedUntil)) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&until, "until", "", "Wake time: a duration such as 90m, 3h or 1d, or an RFC 3339 timestamp")
	f.BoolVar(&indefinite, "indefinite", false, "Snooze until new input, a question, a permission prompt or an error wakes it")
	f.BoolVar(&clear, "clear", false, "Wake the workspace now")
	return cmd
}

// snoozeRequest builds the snooze request for exactly one of --until, --indefinite and --clear.
func snoozeRequest(workspaceID, until string, indefinite, clear bool, now time.Time) (protocol.WorkspaceSnoozeRequest, error) {
	req := protocol.WorkspaceSnoozeRequest{WorkspaceID: workspaceID, Indefinite: indefinite, Clear: clear}
	until = strings.TrimSpace(until)
	set := 0
	for _, on := range []bool{until != "", indefinite, clear} {
		if on {
			set++
		}
	}
	if set != 1 {
		return req, errors.New("pass exactly one of --until, --indefinite and --clear")
	}
	if until == "" {
		return req, nil
	}
	if d, err := protocol.ParseDuration(until); err == nil {
		t := now.Add(d)
		req.Until = &t
		return req, nil
	}
	t, err := time.Parse(time.RFC3339, until)
	if err != nil {
		return req, fmt.Errorf("--until must be a duration such as 3h or 1d or an RFC 3339 timestamp: %w", err)
	}
	req.Until = &t
	return req, nil
}

func describeSnooze(until *time.Time) string {
	switch {
	case until == nil:
		return "awake"
	case protocol.IsSnoozeIndefinite(until):
		return "snoozed until woken"
	}
	return "snoozed until " + until.Local().Format("2006-01-02 15:04")
}
