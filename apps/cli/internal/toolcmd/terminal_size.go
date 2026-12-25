//go:build !js

package toolcmd

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxTerminalSide bounds a terminal's columns and rows: the daemon keeps a screen of that size in memory.
const maxTerminalSide = 1000

// terminalState says what a terminal does: what the session in it reported, else whether a command runs, else how the shell ended.
func terminalState(t protocol.TerminalInfo) string {
	switch {
	case t.ExitCode != nil:
		return fmt.Sprintf("exited (%d)", *t.ExitCode)
	case t.Activity != nil && t.Activity.AttentionReason != "":
		return t.Activity.AttentionReason
	case t.Activity != nil && t.Activity.State != "":
		return t.Activity.State
	case t.CommandRunning || t.Busy:
		return "running"
	}
	return "-"
}

func newTerminalResizeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resize <terminal-id> <columns> <rows>",
		Short: "Set a terminal's size, until a window that shows it sets its own",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			var size [2]int
			for i, name := range []string{"columns", "rows"} {
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n < 1 || n > maxTerminalSide {
					return fmt.Errorf("%s must be a number from 1 to %d, not %q", name, maxTerminalSide, args[i+1])
				}
				size[i] = n
			}
			return withTerminalClient(func(ctx context.Context, cl *client.Client) error {
				id, err := resolveTerminalID(ctx, cl, args[0])
				if err != nil {
					return err
				}
				conn, err := cl.OpenTerminalConn(ctx, id)
				if err != nil {
					return err
				}
				defer conn.Close()
				if err := conn.Resize(size[0], size[1]); err != nil {
					return err
				}
				// The daemon does not answer a resize, so the new size is read back.
				for {
					list, err := cl.ListTerminals(ctx, "")
					if err != nil {
						return err
					}
					for _, t := range list {
						if t.ID == id && t.Cols == size[0] && t.Rows == size[1] {
							cmdutil.PrintOutput(t, func() { fmt.Printf("%s %dx%d\n", t.ID, t.Cols, t.Rows) })
							return nil
						}
					}
					select {
					case <-ctx.Done():
						return fmt.Errorf("terminal %s did not take the size: %w", id, ctx.Err())
					case <-time.After(50 * time.Millisecond):
					}
				}
			})
		},
	}
}
