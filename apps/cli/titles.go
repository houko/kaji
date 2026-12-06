//go:build !js

package main

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// newAgentTitleCmd groups the agent title commands: regenerate the title with the metadata model.
func newAgentTitleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "title", Short: "Generate agent titles with the metadata generation model"}
	var force bool
	regen := &cobra.Command{
		Use:   "regenerate <agent-id>",
		Short: "Replace an agent's title with one generated from its first prompt and reply",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(metadataRequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := resolveAgent(ctx, cl, args[0])
				if err != nil {
					return err
				}
				saved, err := cl.RegenerateAgentTitle(ctx, a.ID, force)
				if err != nil {
					return err
				}
				printTitle(saved.ID, saved.Title, saved.TitleSource)
				return nil
			})
		},
	}
	regen.Flags().BoolVar(&force, "force", false, "Also replace a title the user chose")
	cmd.AddCommand(regen)
	return cmd
}

// newWorkspaceTitleCmd groups the workspace title commands: regenerate the title with the metadata model.
func newWorkspaceTitleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "title", Short: "Generate workspace titles with the metadata generation model"}
	var force bool
	regen := &cobra.Command{
		Use:   "regenerate <workspace-id>",
		Short: "Replace a workspace's title with one generated from its first prompt (the branch keeps its name)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(metadataRequestTimeout, func(ctx context.Context, cl *client.Client) error {
				saved, err := cl.RegenerateWorkspaceTitle(ctx, args[0], force)
				if err != nil {
					return err
				}
				printTitle(saved.ID, saved.Title, saved.TitleSource)
				return nil
			})
		},
	}
	regen.Flags().BoolVar(&force, "force", false, "Also replace a title the user chose")
	cmd.AddCommand(regen)
	return cmd
}

func printTitle(id, title string, source protocol.TitleSource) {
	printOutput(map[string]any{"id": id, "title": title, "titleSource": source}, func() { fmt.Printf("%s: %s\n", id, title) })
}
