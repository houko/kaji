//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionReadCmd is `kaji session read`, the CLI side of the read_session tool.
func newSessionReadCmd() *cobra.Command {
	var question string
	var maxChars int
	cmd := &cobra.Command{
		Use:   "read <session-id>",
		Short: "Answer a question from a session's conversation, with cited timeline entries",
		Long:  "Answer a question from a session's conversation, archived or very long, without paging through it. A reader model searches the conversation, answers with cited timeline sequences and lists findings a later message revised. Name a session on a connected host as <serverId>/<session-id>.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(question) == "" {
				return errors.New("--question is required")
			}
			ctx, cancel := context.WithTimeout(context.Background(), protocol.SessionReadTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			ref := args[0]
			if serverID, _, ok := protocol.ParseSessionRef(ref); !ok || serverID == "" {
				a, err := cmdutil.ResolveSession(ctx, cl, ref)
				if err != nil {
					return err
				}
				ref = a.ID
			}
			res, err := cl.ReadSession(ctx, protocol.SessionReadRequest{SessionID: ref, Question: question, MaxChars: maxChars})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() { printSessionRead(res) })
			return nil
		},
	}
	cmd.Flags().StringVar(&question, "question", "", "What to find out from the conversation")
	cmd.Flags().IntVar(&maxChars, "max-chars", 0, fmt.Sprintf("Conversation text the reader looks at per round (default %d)", protocol.SessionReadDefaultMaxChars))
	return cmd
}

func printSessionRead(res protocol.SessionReadResult) {
	fmt.Println(res.Answer)
	if len(res.Citations) > 0 {
		fmt.Println("\nCitations:")
		for _, c := range res.Citations {
			fmt.Printf("  #%d %s\n", c.Seq, strings.Join(strings.Fields(c.Excerpt), " "))
		}
	}
	if len(res.Superseded) > 0 {
		fmt.Println("\nSuperseded:")
		for _, s := range res.Superseded {
			fmt.Printf("  #%d revised by #%d: %s\n", s.Seq, s.BySeq, s.Note)
		}
	}
	for _, w := range res.Warnings {
		fmt.Println("\nWarning: " + w)
	}
	if res.Truncated {
		fmt.Println("\nThe conversation did not fit; older matches were left out. Raise --max-chars to include them.")
	}
}
