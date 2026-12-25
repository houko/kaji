//go:build !js

package gitcmd

import (
	"context"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

// listTrackerIssues prints the issues of the Linear or Jira account the daemon is configured with.
func listTrackerIssues(tracker, state string, limit int) error {
	if tracker != "linear" && tracker != "jira" {
		return fmt.Errorf("--tracker must be linear or jira, not %q", tracker)
	}
	if state != "open" && state != "all" {
		return fmt.Errorf("--tracker %s lists --state open or all, not %q", tracker, state)
	}
	return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
		list := cl.ListLinearIssues
		if tracker == "jira" {
			list = cl.ListJiraIssues
		}
		issues, err := list(ctx, state, limit)
		if err != nil {
			return err
		}
		cmdutil.PrintOutput(issues, func() {
			rows := make([][]string, len(issues))
			for i, is := range issues {
				rows[i] = []string{is.Identifier, cmdutil.OrDash(is.State), is.Title, is.URL}
			}
			cmdutil.PrintTable([]string{"ISSUE", "STATE", "TITLE", "URL"}, rows)
		})
		return nil
	})
}
