//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type sessionBriefOutput struct {
	SessionID       string `json:"sessionId"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	ProfileName     string `json:"profileName,omitempty"`
	protocol.SessionBrief
	Rules []protocol.AppliedRule `json:"rules,omitempty"`
}

func newSessionBriefCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "brief <session-id>",
		Short: "Show what a session was told at its start besides its prompt: task rules, instructions of its creator or profile, MCP servers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				brief, err := cl.SessionBrief(ctx, a.ID)
				if err != nil {
					return err
				}
				out := sessionBriefOutput{SessionID: a.ID, ParentSessionID: a.ParentSessionID, ProfileName: a.ProfileName, SessionBrief: brief, Rules: a.Rules}
				cmdutil.PrintOutput(out, func() {
					fmt.Printf("Session:     %s (%s)\nCreated by:  %s\nProfile:     %s\nMCP servers: %s\n", a.ID, cmdutil.OrDash(a.Title), cmdutil.FirstNonEmpty(a.ParentSessionID, "user"), cmdutil.OrDash(a.ProfileName), cmdutil.OrDash(strings.Join(brief.McpServers, ", ")))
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
