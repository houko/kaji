//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// boardTarget is the --project / --board pair the board commands resolve a board from.
type boardTarget struct {
	projectID string
	boardID   string
}

func (t *boardTarget) bind(cmd *cobra.Command) {
	t.bindProject(cmd)
	refVar(cmd.Flags(), &t.boardID, "board", "Board ID (default: the project's first board)")
}

func (t *boardTarget) bindProject(cmd *cobra.Command) {
	refVar(cmd.Flags(), &t.projectID, "project", "Project ID (default: the project of the current workspace)")
}

// refFlag is a flag that names something. It refuses an empty value, as from an unset shell variable, because the command would then act on its default instead.
type refFlag string

func refVar(f *pflag.FlagSet, p *string, name, usage string) { f.Var((*refFlag)(p), name, usage) }

func (v *refFlag) String() string { return string(*v) }
func (v *refFlag) Type() string   { return "string" }
func (v *refFlag) Set(s string) error {
	if s = strings.TrimSpace(s); s == "" {
		return errors.New("it must not be empty")
	}
	*v = refFlag(s)
	return nil
}

// project is the explicit project, else the project of the workspace this command runs in.
func (t boardTarget) project(ctx context.Context, cl *client.Client) (string, error) {
	if t.projectID != "" {
		return t.projectID, nil
	}
	return cmdutil.CurrentProjectID(ctx, cl)
}

// board resolves the board a command acts on.
func (t boardTarget) board(ctx context.Context, cl *client.Client) (protocol.Board, error) {
	if t.boardID != "" {
		res, err := cl.ListBoardCards(ctx, t.boardID)
		return res.Board, err
	}
	projectID, err := t.project(ctx, cl)
	if err != nil {
		return protocol.Board{}, err
	}
	list, err := cl.ListBoards(ctx, projectID)
	if err != nil {
		return protocol.Board{}, err
	}
	if len(list) == 0 {
		return protocol.Board{}, fmt.Errorf("project %s has no board", projectID)
	}
	return list[0], nil
}

// NewBoardCmd plans and dispatches work on a project's Kanban board (Alma's `alma board`).
func NewBoardCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "board", Short: "Plan work as Kanban cards that start their own worktree and session"}
	cmd.AddCommand(newBoardLsCmd(), newBoardCardsCmd(), newBoardAddCmd(), newBoardStartCmd(), newBoardSendBackCmd(), newBoardAcceptCmd(), newBoardAutoRunCmd())
	cmd.AddCommand(boardEditCmds()...)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func newBoardLsCmd() *cobra.Command {
	var target boardTarget
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List a project's boards",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				projectID, err := target.project(ctx, cl)
				if err != nil {
					return err
				}
				list, err := cl.ListBoards(ctx, projectID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, b := range list {
						rows[i] = []string{b.ID, b.Name, cmdutil.OrDash(b.Provider), boardAutoRunLabel(b)}
					}
					cmdutil.PrintTable([]string{"BOARD ID", "NAME", "PROVIDER", "AUTO-RUN"}, rows)
				})
				return nil
			})
		},
	}
	target.bindProject(cmd)
	return cmd
}

func newBoardCardsCmd() *cobra.Command {
	var target boardTarget
	var status string
	cmd := &cobra.Command{
		Use:   "cards",
		Short: "List a board's cards by column",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var only protocol.WorkspaceBoardStatus
			if strings.TrimSpace(status) != "" {
				st, err := protocol.ParseBoardCardStatus(status)
				if err != nil {
					return err
				}
				only = st
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				res, err := cl.ListBoardCards(ctx, b.ID)
				if err != nil {
					return err
				}
				cards := []protocol.BoardCard{}
				for _, c := range res.Cards {
					if only == "" || c.Status == only {
						cards = append(cards, c)
					}
				}
				printBoardCards(cards)
				return nil
			})
		},
	}
	target.bind(cmd)
	cmd.Flags().StringVar(&status, "status", "", "Only cards in this column: todo, in_progress, review or done")
	return cmd
}

func newBoardAddCmd() *cobra.Command {
	var target boardTarget
	var card protocol.BoardCard
	var issue cmdutil.IssueRef
	var attach cmdutil.AttachFlags
	cmd := &cobra.Command{
		Use:   "add [title]",
		Short: "Add a card to the bottom of To do, also from an issue",
		Long:  "Add a card to the bottom of To do.\n\nWith --issue the card stands for an issue: its title is the issue's unless you give one, and its prompt the project's issue prompt filled with the issue unless you give --prompt. An issue the project already has a card for adds none, and prints that card. Nothing is written to the issue.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := attach.Read()
			if err != nil {
				return err
			}
			if len(args) > 0 {
				card.Title = args[0]
			}
			switch {
			case issue.Ref != "":
				if err := issue.Check(); err != nil {
					return err
				}
			case issue.Tracker != "":
				return errors.New("--tracker goes with --issue")
			case strings.TrimSpace(card.Title) == "":
				return errors.New("a card needs a title, or --issue")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout+cmdutil.UploadTimeout(files), func(ctx context.Context, cl *client.Client) error {
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				card.Provider = strings.ToLower(strings.TrimSpace(card.Provider))
				if err := checkBoardChoice(ctx, cl, b.ProjectID, cmdutil.ProviderChoice{Model: card.Model, Mode: card.ModeID}, card.Provider, b.Provider); err != nil {
					return err
				}
				card.BoardID = b.ID
				if card.Attachments, err = attachToBoard(ctx, cl, b, files); err != nil {
					return err
				}
				saved, err := addBoardCard(ctx, cl, b, card, issue)
				if err != nil {
					return err
				}
				printBoardCards([]protocol.BoardCard{saved})
				return nil
			})
		},
	}
	target.bind(cmd)
	f := cmd.Flags()
	f.StringVar(&card.Prompt, "prompt", "", "What the card's session is asked to do (default: the title, or the issue)")
	refVar(f, &issue.Ref, "issue", "Make the card from this issue: its number on the repository's forge, or its key with --tracker")
	refVar(f, &issue.Tracker, "tracker", "linear or jira: --issue is a key such as ENG-42 of the account the daemon is configured with")
	f.StringVar(&card.Provider, "provider", "", "Agent provider for this card (default: the board's)")
	f.StringVar(&card.Model, "model", "", "Model for this card (default: the board's)")
	f.StringVar(&card.ModeID, "mode", "", "Session mode for this card (default: the board's)")
	attach.Bind(f)
	return cmd
}

// addBoardCard adds card to b, from an issue when ref names one.
func addBoardCard(ctx context.Context, cl *client.Client, b protocol.Board, card protocol.BoardCard, ref cmdutil.IssueRef) (protocol.BoardCard, error) {
	if ref.Ref == "" {
		return cl.UpsertBoardCard(ctx, card)
	}
	dir, err := projectDir(ctx, cl, b.ProjectID)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	issue, err := ref.Read(ctx, cl, dir)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	return cl.AddIssueCard(ctx, card, *issue)
}

// attachToBoard uploads files into the board's project, whose directory outlives the worktree a card is worked on in.
func attachToBoard(ctx context.Context, cl *client.Client, b protocol.Board, files []cmdutil.LocalFile) ([]protocol.SessionAttachment, error) {
	if len(files) == 0 {
		return nil, nil
	}
	dir, err := projectDir(ctx, cl, b.ProjectID)
	if err != nil {
		return nil, err
	}
	return cmdutil.Upload(ctx, cl, dir, files)
}

func projectDir(ctx context.Context, cl *client.Client, projectID string) (string, error) {
	list, err := cl.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(p protocol.Project) bool { return p.ID == projectID })
	if i < 0 {
		return "", fmt.Errorf("project not found: %s", projectID)
	}
	return list[i].Path, nil
}

func newBoardStartCmd() *cobra.Command {
	var sessionRef string
	cmd := &cobra.Command{
		Use:   "start <card>",
		Short: "Start a To do card in its own worktree workspace and session, or in an existing session's chat",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Starting creates a worktree, which may take longer than a plain request.
			return cmdutil.WithClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				req := protocol.BoardCardStartRequest{CardID: args[0]}
				if sessionRef != "" {
					ag, err := cmdutil.ResolveSession(ctx, cl, sessionRef)
					if err != nil {
						return err
					}
					req.SessionID, req.Send = ag.ID, true
				}
				saved, err := cl.StartBoardCard(ctx, req)
				if err != nil {
					return err
				}
				printBoardCards([]protocol.BoardCard{saved})
				return nil
			})
		},
	}
	refVar(cmd.Flags(), &sessionRef, "session", "Run the card in this existing session's chat instead of a new worktree and session")
	return cmd
}

func newBoardSendBackCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "send-back <card> <message>",
		Short: "Send a card's session a message and return the card to in progress",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				saved, err := cl.SendBackBoardCard(ctx, args[0], args[1])
				if err != nil {
					return err
				}
				printBoardCards([]protocol.BoardCard{saved})
				return nil
			})
		},
	}
}

func newBoardAcceptCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "accept <card>",
		Short: "Accept a card: move it to done",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				saved, err := cl.AcceptBoardCard(ctx, args[0])
				if err != nil {
					return err
				}
				printBoardCards([]protocol.BoardCard{saved})
				return nil
			})
		},
	}
}

func newBoardAutoRunCmd() *cobra.Command {
	var target boardTarget
	var concurrency int
	var pause string
	cmd := &cobra.Command{
		Use:       "autorun [on|off]",
		Short:     "Keep up to --concurrency cards in progress, starting the top To do cards as others finish",
		Long:      "Keep up to --concurrency cards in progress, starting the top To do cards as others finish. In the --pause hours it starts nothing: the cards that run go on, and you can still start one yourself. Without on or off only what the flags name changes.",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var enabled *bool
			if len(args) > 0 {
				on := strings.EqualFold(args[0], "on")
				if !on && !strings.EqualFold(args[0], "off") {
					return fmt.Errorf("want on or off, not %q", args[0])
				}
				enabled = &on
			} else if !cmd.Flags().Changed("concurrency") && !cmd.Flags().Changed("pause") {
				return errors.New("nothing to change; pass on or off, --concurrency or --pause")
			}
			req := protocol.BoardAutoRunSetRequest{Concurrency: concurrency}
			if cmd.Flags().Changed("pause") {
				hours, err := protocol.NormalizePauseHours(pause)
				if err != nil {
					return fmt.Errorf("--pause: %w", err)
				}
				req.Pause = &hours
			}
			if cmd.Flags().Changed("concurrency") && (concurrency < protocol.MinBoardAutoRunConcurrency || concurrency > protocol.MaxBoardAutoRunConcurrency) {
				return fmt.Errorf("--concurrency must be %d to %d", protocol.MinBoardAutoRunConcurrency, protocol.MaxBoardAutoRunConcurrency)
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if req.Pause != nil && !cl.ServerInfo().Features.BoardPause {
					return errors.New("this daemon is too old for pause hours; update it first")
				}
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				req.BoardID, req.Enabled = b.ID, b.AutoRun.Enabled
				if enabled != nil {
					req.Enabled = *enabled
				}
				saved, err := cl.UpdateBoardAutoRun(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Printf("%s: auto-run %s\n", saved.Name, boardAutoRunLabel(saved)) })
				return nil
			})
		},
	}
	target.bind(cmd)
	cmd.Flags().IntVar(&concurrency, "concurrency", 0, "Cards to keep in progress, 1 to 20 (default: keep the board's, 5 for a new board)")
	cmd.Flags().StringVar(&pause, "pause", "", "Hours in which auto-run starts nothing, on the clock of the daemon's computer, such as \"14:00-18:00, 22-6\"; empty for none")
	return cmd
}

func boardAutoRunLabel(b protocol.Board) string {
	if !b.AutoRun.Enabled {
		return "off"
	}
	label := fmt.Sprintf("on (%d)", b.AutoRun.EffectiveConcurrency())
	if until := b.AutoRun.PausedUntil; until != nil {
		return label + ", paused until " + until.Local().Format("15:04")
	}
	if b.AutoRun.Pause != "" {
		return label + ", paused " + b.AutoRun.Pause
	}
	return label
}

func printBoardCards(cards []protocol.BoardCard) {
	cmdutil.PrintOutput(cards, func() {
		rows := make([][]string, len(cards))
		for i, c := range cards {
			state := string(c.Status)
			if c.NeedsYou {
				state += " (needs you)"
			}
			note := c.Error
			if note == "" && c.Issue != nil && c.Issue.Closing {
				note = c.Issue.Ref() + " is about to be closed"
			}
			if note == "" {
				note = protocol.PreviewText(c.LastMessage)
			}
			title := c.Title
			if c.Issue != nil {
				title = c.Issue.Ref() + " " + title
			}
			rows[i] = []string{c.ID, state, title, cmdutil.OrDash(c.WorkspaceID), cmdutil.OrDash(note)}
		}
		cmdutil.PrintTable([]string{"CARD ID", "STATUS", "TITLE", "WORKSPACE", "NOTE"}, rows)
	})
}
