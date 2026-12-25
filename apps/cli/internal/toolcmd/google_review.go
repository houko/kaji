//go:build !js

package toolcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newGoogleMailReviewCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "review <draft.json>",
		Short: "Check that a saved draft is still what Gmail holds, and show what would be sent",
		Long:  "Check that a draft saved by kaji google mail draft, or read from standard input with -, is still what Gmail holds, and show what kaji google mail send would send. Nothing is sent.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := readInput(cmd.InOrStdin(), args[0])
			if err != nil {
				return err
			}
			var d protocol.GoogleWorkDraft
			if err := json.Unmarshal(b, &d); err != nil {
				return fmt.Errorf("not a saved draft: %w", err)
			}
			if d.ID == "" || d.Version == "" {
				return errors.New("not a saved draft, create one with kaji google mail draft --save")
			}
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.GoogleWorkMailReview(ctx, d)
				if err != nil {
					return err
				}
				if !res.OK {
					return errors.New("the draft was changed in Gmail since it was saved")
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Unchanged in Gmail\nFrom: %s\nTo: %s\nSubject: %s\n\n%s\n", d.Account, d.To, d.Subject, d.Body)
				})
				return nil
			})
		},
	}
}
