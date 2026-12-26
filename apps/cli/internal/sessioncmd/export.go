//go:build !js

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

// exportedSession is what `session export` writes as JSON or YAML.
type exportedSession struct {
	Session protocol.SessionSnapshot `json:"session"`
	Rows    []protocol.TimelineRow   `json:"rows"`
}

func newSessionExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "export <session-id>",
		Short:   "Print a session's whole conversation as Markdown, or with --json everything the daemon keeps of it",
		Long:    "Print a session's whole conversation. Markdown has the messages and names the tools that ran. With --json it is every entry of the timeline as the daemon keeps it, with the input and output of tools.",
		Example: "  kaji session export 3e01 > chat.md\n  kaji session export 3e01 --json > chat.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				var out exportedSession
				var err error
				if out.Session, err = cmdutil.ResolveSession(ctx, cl, args[0]); err != nil {
					return err
				}
				if out.Rows, err = fetchAllTimeline(ctx, cl, out.Session.ID); err != nil {
					return err
				}
				if len(out.Rows) == 0 {
					return fmt.Errorf("session %s has no conversation yet", out.Session.ID)
				}
				cmdutil.PrintOutput(out, func() {
					fmt.Println(strings.TrimSpace(protocol.ConversationMarkdown(out.Session, out.Rows)))
				})
				return nil
			})
		},
	}
}
