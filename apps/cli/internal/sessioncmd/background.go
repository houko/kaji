package sessioncmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// withDaemonClient dials the daemon and runs fn with a bounded context.
func withDaemonClient(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

func newSessionBackgroundCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "background", Aliases: []string{"bg"}, Short: "Inspect and stop a session's background work"}
	lsCmd := &cobra.Command{
		Use:   "ls <session-id>",
		Short: "List a session's background shells, monitors and heartbeats",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemonClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				res, err := cl.ListBackgroundWork(ctx, a.ID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res.Items, func() {
					if len(res.Items) == 0 {
						fmt.Println("No background work")
						return
					}
					for _, it := range res.Items {
						title := it.Description
						if title == "" {
							title = it.Command
						}
						fmt.Printf("%-28s %-10s %-9s %s\n", it.ID, it.Kind, time.Since(it.StartedAt).Round(time.Second), title)
						if it.Command != "" && it.Command != title {
							fmt.Printf("%-28s %-10s %-9s $ %s\n", "", "", "", it.Command)
						}
					}
				})
				return nil
			})
		},
	}
	stopCmd := &cobra.Command{
		Use:   "stop <session-id> <item-id>",
		Short: "Stop one background work item",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemonClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				res, err := cl.ListBackgroundWork(ctx, a.ID)
				if err != nil {
					return err
				}
				var item *protocol.BackgroundWorkItem
				for i := range res.Items {
					if res.Items[i].ID == args[1] {
						item = &res.Items[i]
						break
					}
				}
				if item == nil {
					return fmt.Errorf("session %s has no background work %q", a.ID, args[1])
				}
				if !item.CanStop {
					return fmt.Errorf("background work %q cannot be stopped", args[1])
				}
				out, err := cl.StopBackgroundWork(ctx, a.ID, item.ID, item.StopToken)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(out, func() { fmt.Printf("Stopped %s\n", item.ID) })
				return nil
			})
		},
	}
	cmd.AddCommand(lsCmd, stopCmd)
	return cmd
}

// subagentTranscript reads a provider subagent's transcript to its end. A page ends after a number of rows or bytes, whichever comes first.
func subagentTranscript(ctx context.Context, cl *client.Client, sessionID, subagentID string) (protocol.ProviderSubagentTimelineResponse, error) {
	var out protocol.ProviderSubagentTimelineResponse
	var after int64
	for {
		page, err := cl.FetchProviderSubagentTimeline(ctx, protocol.ProviderSubagentTimelineRequest{ParentSessionID: sessionID, SubagentID: subagentID, AfterSequence: after, Limit: 500})
		if err != nil {
			return page, err
		}
		page.Rows = append(out.Rows, page.Rows...)
		out = page
		if !page.HasMore || len(page.Rows) == 0 || page.Rows[len(page.Rows)-1].Sequence <= after {
			return out, nil
		}
		after = page.Rows[len(page.Rows)-1].Sequence
	}
}

func newSessionSubagentsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "subagents", Short: "Manage a session's subagents"}
	var includeDismissed bool
	lsCmd := &cobra.Command{
		Use:   "ls <session-id>",
		Short: "List child sessions and provider subagents of a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemonClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				sessions, err := cl.ListSessions(ctx, "", false)
				if err != nil {
					return err
				}
				var children []protocol.SessionSnapshot
				for _, child := range sessions {
					if child.ParentSessionID == a.ID {
						children = append(children, child)
					}
				}
				subs, err := cl.ListProviderSubagents(ctx, a.ID, includeDismissed)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"sessions": children, "providerSubagents": subs.Subagents}, func() {
					if len(children) == 0 && len(subs.Subagents) == 0 {
						fmt.Println("No subagents")
						return
					}
					for _, a := range children {
						kind := "session"
						if a.SideChatOf != "" {
							kind = "side-chat"
						}
						line := fmt.Sprintf("%-9s %-22s %-10s %s", kind, a.ID, sessionState(a), a.Title)
						if detail := cmdutil.FirstNonEmpty(turnElapsed(a), waitingLabel(a.WaitingOn)); detail != "" {
							line += " (" + detail + ")"
						}
						fmt.Println(line)
					}
					for _, s := range subs.Subagents {
						label := strings.TrimSpace(s.Title + " " + s.Description)
						if s.Background {
							label += " (background)"
						}
						fmt.Printf("%-9s %-22s %-10s %s\n", s.Provider, s.ID, s.Status, label)
					}
				})
				return nil
			})
		},
	}
	lsCmd.Flags().BoolVar(&includeDismissed, "all", false, "Include dismissed provider subagents")
	logsCmd := &cobra.Command{
		Use:   "logs <session-id> <subagent-id>",
		Short: "Print a provider subagent's transcript",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemonClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				tl, err := subagentTranscript(ctx, cl, a.ID, args[1])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(tl, func() {
					for _, r := range tl.Rows {
						text := strings.TrimSpace(r.Item.Text)
						if r.Item.Type == protocol.TimelineToolCall {
							text = r.Item.ToolName + " (" + string(r.Item.ToolStatus) + ")"
						}
						fmt.Printf("[%d %s] %s\n", r.Sequence, r.Item.Type, text)
					}
				})
				return nil
			})
		},
	}
	detachCmd := &cobra.Command{
		Use:   "detach <child-session-id>",
		Short: "Turn a child session into a standalone session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemonClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				ag, err := cl.DetachSession(ctx, a.ID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(ag, func() { fmt.Printf("Detached %s\n", ag.ID) })
				return nil
			})
		},
	}
	archiveCmd := &cobra.Command{
		Use:   "archive-finished <session-id>",
		Short: "Archive finished child sessions and dismiss finished provider subagents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemonClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				res, err := cl.ArchiveFinishedSubagents(ctx, a.ID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Archived %d session(s), dismissed %d provider subagent(s)\n", len(res.ArchivedSessionIDs), len(res.DismissedSubagentIDs))
				})
				if len(res.Failures) > 0 {
					return fmt.Errorf("not all subagents were archived: %s", strings.Join(res.Failures, "; "))
				}
				return nil
			})
		},
	}
	cmd.AddCommand(lsCmd, logsCmd, detachCmd, archiveCmd, newSubagentsDismissCmd(), newSubagentsModelCmd())
	return cmd
}
