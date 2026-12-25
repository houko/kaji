//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewSearchCmd() *cobra.Command {
	var file, workspaceID string
	var offset, limit int
	cmd := &cobra.Command{
		Use:   "search [query]",
		Short: "Search session conversations by text, fields and touched files",
		Long:  "Search session titles, messages, tool calls and touched files. Terms must all appear, \"quoted phrases\" match exactly and -term excludes. Fields narrow the search: in:title|messages|tools, provider:, model:, status:running|idle|error|attention, workspace:, project:, label:, archived:true|false|any, pinned:true, parent:<sessionId>, file:<path or glob>, pr:true|false|<number>, after: and before: (ISO date, today, yesterday, 24h, 3d, 2w). --file lists the sessions that changed a file instead, newest first.",
		Example: `  kaji search provider:claude "rate limit" after:3d
  kaji search --file src/server/auth.ts`,
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.Join(args, " ")
			if file == "" && strings.TrimSpace(query) == "" {
				return errors.New("give a query or --file")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if file != "" {
				res, err := cl.FindSessions(ctx, protocol.FindSessionsRequest{Path: file, WorkspaceID: workspaceID, Limit: limit})
				if err != nil {
					return err
				}
				ids := make([]string, 0, len(res.Rows))
				seen := make(map[string]struct{}, len(res.Rows))
				for _, r := range res.Rows {
					if _, dup := seen[r.SessionID]; !dup {
						seen[r.SessionID] = struct{}{}
						ids = append(ids, r.SessionID)
					}
				}
				cmdutil.PrintOutputIDs(res, ids, func() {
					if len(res.Rows) == 0 {
						fmt.Println("No session changed a matching file.")
						return
					}
					for _, r := range res.Rows {
						fmt.Printf("%s  [%s #%d] %s  %s (%s)\n", r.Timestamp.Local().Format("2006-01-02 15:04"), r.SessionID, r.TurnSeq, r.SessionTitle, r.Path, r.Source)
					}
				})
				return nil
			}
			res, err := cl.SearchChats(ctx, protocol.SearchSessionsRequest{Query: query, WorkspaceID: workspaceID, Limit: limit, Offset: offset})
			if err != nil {
				return err
			}
			if !cmdutil.StructuredOutput() {
				for _, w := range res.Warnings {
					fmt.Fprintln(os.Stderr, "warning:", w)
				}
			}
			ids := make([]string, 0, len(res.Matches))
			seen := make(map[string]struct{}, len(res.Matches))
			for _, m := range res.Matches {
				if _, dup := seen[m.SessionID]; !dup {
					seen[m.SessionID] = struct{}{}
					ids = append(ids, m.SessionID)
				}
			}
			cmdutil.PrintOutputIDs(res, ids, func() {
				if len(res.Matches) == 0 {
					fmt.Println("No matches.")
					return
				}
				for _, m := range res.Matches {
					fmt.Printf("[%s #%d] %s (%s): %s\n", m.SessionID, m.Sequence, m.SessionTitle, m.MatchKind, m.Snippet)
				}
				if res.HasMore {
					fmt.Printf("More matches: --offset %d\n", offset+len(res.Matches))
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "List the sessions that changed this file, directory or glob")
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Search only this workspace ID")
	cmd.Flags().IntVar(&offset, "offset", 0, "Skip this many matches")
	cmd.Flags().IntVar(&limit, "limit", 30, "Maximum matches")
	cmdutil.AddOnFlag(cmd)
	return cmd
}
