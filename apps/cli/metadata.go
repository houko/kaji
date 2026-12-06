//go:build !js

package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/packages/client"
)

// metadataRequestTimeout leaves room for the daemon's five minute generation deadline.
const metadataRequestTimeout = 6 * time.Minute

func newMetadataCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "metadata", Short: "Draft commit messages and pull request text with the metadata generation model"}
	var cwd, base string

	commitCmd := &cobra.Command{
		Use:   "commit-message",
		Short: "Draft a commit message for the staged (or all uncommitted) changes",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), metadataRequestTimeout)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			msg, err := cl.GenerateCommitMessage(ctx, cwd)
			if err != nil {
				return err
			}
			printOutput(map[string]string{"message": msg}, func() { fmt.Println(msg) })
			return nil
		},
	}
	commitCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")

	prCmd := &cobra.Command{
		Use:   "pr",
		Short: "Draft a pull request title and body from the diff against the base branch",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), metadataRequestTimeout)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			pr, err := cl.GeneratePullRequestText(ctx, cwd, base)
			if err != nil {
				return err
			}
			printOutput(pr, func() { fmt.Printf("%s\n\n%s\n", pr.Title, pr.Body) })
			return nil
		},
	}
	prCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	prCmd.Flags().StringVar(&base, "base", "", "Base branch (default: the repository's default branch)")

	cmd.AddCommand(commitCmd, prCmd)
	return cmd
}
