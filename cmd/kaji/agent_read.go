//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// agentReadTimeout bounds one read: up to protocol.AgentReadMaxRounds model rounds plus a citation retry.
const agentReadTimeout = 20 * time.Minute

// newAgentReadCmd is `kaji agent read`, the CLI side of the read_agent tool.
func newAgentReadCmd() *cobra.Command {
	var question string
	var maxChars int
	cmd := &cobra.Command{
		Use:   "read <agent-id>",
		Short: "Answer a question from an agent's conversation, with cited timeline entries",
		Long:  "Answer a question from an agent's conversation, archived or very long, without paging through it. A reader model searches the conversation, answers with cited timeline sequences and lists findings a later message revised. Name an agent on a connected host as <serverId>/<agentId>.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(question) == "" {
				return errors.New("--question is required")
			}
			ctx, cancel := context.WithTimeout(context.Background(), agentReadTimeout)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			ref := args[0]
			if serverID, _, ok := protocol.ParseAgentRef(ref); !ok || serverID == "" {
				a, err := resolveAgent(ctx, cl, ref)
				if err != nil {
					return err
				}
				ref = a.ID
			}
			res, err := cl.ReadAgent(ctx, protocol.AgentReadRequest{AgentID: ref, Question: question, MaxChars: maxChars})
			if err != nil {
				return err
			}
			printOutput(res, func() { printAgentRead(res) })
			return nil
		},
	}
	cmd.Flags().StringVar(&question, "question", "", "What to find out from the conversation")
	cmd.Flags().IntVar(&maxChars, "max-chars", 0, fmt.Sprintf("Conversation text the reader looks at per round (default %d)", protocol.AgentReadDefaultMaxChars))
	return cmd
}

func printAgentRead(res protocol.AgentReadResult) {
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
