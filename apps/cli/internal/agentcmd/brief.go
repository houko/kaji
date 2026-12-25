//go:build !js

package agentcmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type agentBriefOutput struct {
	AgentID       string `json:"agentId"`
	ParentAgentID string `json:"parentAgentId,omitempty"`
	ProfileName   string `json:"profileName,omitempty"`
	protocol.AgentBrief
	Rules []protocol.AppliedRule `json:"rules,omitempty"`
}

func newAgentBriefCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "brief <agent-id>",
		Short: "Show what an agent was told at its start besides its prompt: task rules, instructions of its creator or profile, MCP servers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveAgent(ctx, cl, args[0])
				if err != nil {
					return err
				}
				brief, err := cl.AgentBrief(ctx, a.ID)
				if err != nil {
					return err
				}
				out := agentBriefOutput{AgentID: a.ID, ParentAgentID: a.ParentAgentID, ProfileName: a.ProfileName, AgentBrief: brief, Rules: a.Rules}
				cmdutil.PrintOutput(out, func() {
					fmt.Printf("Agent:       %s (%s)\nCreated by:  %s\nProfile:     %s\nMCP servers: %s\n", a.ID, cmdutil.OrDash(a.Title), cmdutil.FirstNonEmpty(a.ParentAgentID, "user"), cmdutil.OrDash(a.ProfileName), cmdutil.OrDash(strings.Join(brief.McpServers, ", ")))
					for _, r := range a.Rules {
						fmt.Printf("\n--- Rule (%s) ---\n%s\n", cmdutil.FirstNonEmpty(r.Source, r.Scope, r.ID), strings.TrimSpace(r.Body))
					}
					if brief.Instructions != "" {
						fmt.Printf("\n--- Instructions ---\n%s\n", brief.Instructions)
					}
				})
				return nil
			})
		},
	}
}
