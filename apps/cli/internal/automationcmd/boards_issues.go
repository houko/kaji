//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBoardIssuesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "issues",
		Short: "Make a board follow the issues of its repository",
		Long:  "Make a board follow the issues of its repository on GitHub, GitLab or Gitea. Open issues become cards, a card is done when its issue is closed, and it comes back when the issue is reopened. What somebody outside the repository wrote waits for you to start it, even with auto-run on. The daemon looks every few minutes, through gh, glab or tea on its host. It changes nothing in the repository unless you allow it with --write.",
	}
	cmd.AddCommand(newBoardIssuesOnCmd(), newBoardIssuesSyncCmd(), newBoardIssuesOpenCmd(), newBoardIssuesOffCmd())
	return cmd
}

// boardIssuesLabel is how a board follows issues in one line.
func boardIssuesLabel(b protocol.Board) string {
	if b.Issues == nil {
		return "-"
	}
	label := "all open ones"
	if b.Issues.Label != "" {
		label = "open ones labelled " + strconv.Quote(b.Issues.Label)
	}
	if b.Issues.Write {
		label += ", closes them with their cards"
	}
	if b.Issues.More {
		label += " (only the newest came in; --label narrows them down)"
	}
	if b.Issues.Error != "" {
		label += " (last sync failed: " + b.Issues.Error + ")"
	}
	return label
}

// boardIssuesCall runs call for the target board on a daemon that knows how to follow issues, and prints the board it returns.
func boardIssuesCall(target boardTarget, call func(ctx context.Context, cl *client.Client, b protocol.Board) (protocol.Board, error)) error {
	return cmdutil.WithClient(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		if err := requireBoardIssues(cl); err != nil {
			return err
		}
		b, err := target.board(ctx, cl)
		if err != nil {
			return err
		}
		if b, err = call(ctx, cl, b); err != nil {
			return err
		}
		printBoard(b)
		return nil
	})
}

func requireBoardIssues(cl *client.Client) error {
	if !cl.ServerInfo().Features.BoardIssues {
		return errors.New("this daemon is too old for boards that follow issues; update it first")
	}
	return nil
}

func newBoardIssuesOnCmd() *cobra.Command {
	var target boardTarget
	var label string
	var write bool
	cmd := &cobra.Command{
		Use:   "on",
		Short: "Turn the open issues of the repository into cards, and keep both together",
		Long:  "Turn the open issues of the repository into cards, and keep both together. With --write the board also closes the issue of a card that you move to done, and `kaji board issues open` opens an issue from a card; everybody who sees the repository sees that. On a board that follows issues already, a flag that is left out keeps what it was.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return boardIssuesCall(target, func(ctx context.Context, cl *client.Client, b protocol.Board) (protocol.Board, error) {
				req := protocol.BoardIssuesSetRequest{BoardID: b.ID, Follow: true, Label: label, Write: write}
				if b.Issues != nil {
					if !cmd.Flags().Changed("label") {
						req.Label = b.Issues.Label
					}
					if !cmd.Flags().Changed("write") {
						req.Write = b.Issues.Write
					}
				}
				return cl.SetBoardIssues(ctx, req)
			})
		},
	}
	target.bind(cmd)
	cmd.Flags().StringVar(&label, "label", "", "Only issues with this label (empty: all of them)")
	cmd.Flags().BoolVar(&write, "write", false, "Let the board close the issues of cards that are done, and open issues from cards")
	return cmd
}

func newBoardIssuesSyncCmd() *cobra.Command {
	var target boardTarget
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Look at the issues now",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return boardIssuesCall(target, func(ctx context.Context, cl *client.Client, b protocol.Board) (protocol.Board, error) {
				return cl.SyncBoardIssues(ctx, b.ID)
			})
		},
	}
	target.bind(cmd)
	return cmd
}

func newBoardIssuesOffCmd() *cobra.Command {
	var target boardTarget
	cmd := &cobra.Command{
		Use:   "off",
		Short: "Stop following the issues; the cards and the issues stay as they are",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return boardIssuesCall(target, func(ctx context.Context, cl *client.Client, b protocol.Board) (protocol.Board, error) {
				return cl.SetBoardIssues(ctx, protocol.BoardIssuesSetRequest{BoardID: b.ID})
			})
		},
	}
	target.bind(cmd)
	return cmd
}

func newBoardIssuesOpenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open <card>",
		Short: "Open an issue in the repository with the title and prompt of a card, which then stands for it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := requireBoardIssues(cl); err != nil {
					return err
				}
				c, err := cl.OpenBoardIssue(ctx, strings.TrimSpace(args[0]))
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(c, func() {
					fmt.Printf("Opened %s\n", cmdutil.FirstNonEmpty(c.Issue.URL, c.Issue.Ref()))
				})
				return nil
			})
		},
	}
}
