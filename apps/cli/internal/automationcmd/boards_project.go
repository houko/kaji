//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// projectSyncTimeout is how long a sync with a GitHub project may take; the daemon reads its items a hundred at a time.
const projectSyncTimeout = 2 * time.Minute

func newBoardProjectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "Keep a board in step with a GitHub project",
		Long:  "Keep a board in step with a GitHub project. Its issues and drafts that are to do, in progress or in review become cards; a card that moves moves its item, an item that moves on GitHub moves its card, and when both moved the later one counts. What somebody outside the repository wrote waits for you to start it, even with auto-run on. The daemon syncs every few minutes and after a card moved, through gh on its host, which needs the project scope: gh auth refresh -s project.",
	}
	cmd.AddCommand(newBoardProjectLsCmd(), newBoardProjectSetCmd(), newBoardProjectSyncCmd(), newBoardProjectAddCmd(), newBoardProjectOffCmd())
	return cmd
}

// boardProjectLabel is the project of a board in one line.
func boardProjectLabel(b protocol.Board) string {
	if b.Project == nil {
		return "-"
	}
	label := b.Project.Ref()
	if b.Project.Title != "" {
		label += " " + strconv.Quote(b.Project.Title)
	}
	if b.Project.Error != "" {
		label += " (last sync failed: " + b.Project.Error + ")"
	}
	return label
}

func newBoardProjectLsCmd() *cobra.Command {
	var target boardTarget
	var owner string
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List the open GitHub projects a board can be kept in step with",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				list, err := cl.BoardProjects(ctx, b.ID, owner)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, p := range list {
						on := ""
						if b.Project != nil && b.Project.Ref() == p.Ref() {
							on = "this board"
						}
						rows[i] = []string{p.Ref(), p.Title, p.URL, on}
					}
					cmdutil.PrintTable([]string{"PROJECT", "TITLE", "URL", "IN STEP WITH"}, rows)
				})
				return nil
			})
		},
	}
	target.bind(cmd)
	refVar(cmd.Flags(), &owner, "owner", "User or organization whose projects to list (default: the owner of the repository)")
	return cmd
}

func newBoardProjectSetCmd() *cobra.Command {
	var target boardTarget
	names := map[protocol.WorkspaceBoardStatus]*string{}
	cmd := &cobra.Command{
		Use:   "set <project>",
		Short: "Keep a board in step with a GitHub project",
		Long:  "Keep a board in step with a GitHub project, given as its number for one of the owner of the repository, as owner/number or as the address of its page. The columns are the options of the project's Status field called Todo, In Progress, In Review and Done; name them with --todo, --in-progress, --review and --done when they are called something else. A project without one for the review has those cards in progress.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(args[0]) == "" {
				return errors.New("name the project, or end it with kaji board project off")
			}
			req := protocol.BoardProjectSetRequest{Project: args[0]}
			for column, name := range names {
				if *name != "" {
					if req.Statuses == nil {
						req.Statuses = map[protocol.WorkspaceBoardStatus]string{}
					}
					req.Statuses[column] = *name
				}
			}
			return cmdutil.WithClient(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				req.BoardID = b.ID
				if b, err = cl.SetBoardProject(ctx, req); err != nil {
					return err
				}
				printBoard(b)
				return nil
			})
		},
	}
	target.bind(cmd)
	for _, column := range []struct {
		status protocol.WorkspaceBoardStatus
		flag   string
	}{{protocol.BoardTodo, "todo"}, {protocol.BoardInProgress, "in-progress"}, {protocol.BoardInReview, "review"}, {protocol.BoardDone, "done"}} {
		names[column.status] = new(string)
		refVar(cmd.Flags(), names[column.status], column.flag, "The project's status for this column")
	}
	return cmd
}

func newBoardProjectSyncCmd() *cobra.Command {
	var target boardTarget
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Sync a board with its GitHub project now",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				if b, err = cl.SyncBoardProject(ctx, b.ID); err != nil {
					return err
				}
				printBoard(b)
				return nil
			})
		},
	}
	target.bind(cmd)
	return cmd
}

func newBoardProjectAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <card>",
		Short: "Add a card to the GitHub project of its board: its GitHub issue, or a draft",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
				c, err := cl.AddBoardCardToProject(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(c, func() { fmt.Printf("Added card %s to the project\n", c.ID) })
				return nil
			})
		},
	}
}

func newBoardProjectOffCmd() *cobra.Command {
	var target boardTarget
	cmd := &cobra.Command{
		Use:   "off",
		Short: "Stop keeping a board in step with its GitHub project; the cards and the project stay as they are",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				if b, err = cl.SetBoardProject(ctx, protocol.BoardProjectSetRequest{BoardID: b.ID}); err != nil {
					return err
				}
				printBoard(b)
				return nil
			})
		},
	}
	target.bind(cmd)
	return cmd
}
