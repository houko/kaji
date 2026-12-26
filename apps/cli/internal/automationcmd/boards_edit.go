//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func boardEditCmds() []*cobra.Command {
	return []*cobra.Command{newBoardCreateCmd(), newBoardSetCmd(), newBoardDeleteCmd(), newBoardShowCmd(), newBoardEditCmd(), newBoardMoveCmd(), newBoardDeleteCardCmd(), newBoardProjectCmd(), newBoardIssuesCmd()}
}

// bindBoardSettings registers the settings board create and board set share.
func bindBoardSettings(f *pflag.FlagSet, b *protocol.Board) {
	f.StringVar(&b.Provider, "provider", "", "Agent provider for the board's cards (empty: the daemon's default)")
	f.StringVar(&b.Model, "model", "", "Model for the board's cards")
	f.StringVar(&b.ModeID, "mode", "", "Session mode for the board's cards")
	f.StringVar(&b.ThinkingOptionID, "thinking", "", "Thinking level for the board's cards")
	f.StringVar(&b.BaseBranch, "base-branch", "", "Branch card worktrees start from (empty: the project's default branch)")
	f.BoolVar(&b.ArchiveOnAccept, "archive-on-accept", false, "Archive a card's workspace when the card is accepted")
}

func printBoard(b protocol.Board) {
	cmdutil.PrintOutput(b, func() {
		fmt.Printf("%s (%s)\n", b.Name, b.ID)
		fmt.Printf("  project:            %s\n", b.ProjectID)
		fmt.Printf("  provider:           %s\n", cmdutil.OrDash(b.Provider))
		fmt.Printf("  model:              %s\n", cmdutil.OrDash(b.Model))
		fmt.Printf("  mode:               %s\n", cmdutil.OrDash(b.ModeID))
		fmt.Printf("  thinking:           %s\n", cmdutil.OrDash(b.ThinkingOptionID))
		fmt.Printf("  base branch:        %s\n", cmdutil.OrDash(b.BaseBranch))
		fmt.Printf("  archive on accept:  %t\n", b.ArchiveOnAccept)
		fmt.Printf("  auto-run:           %s\n", boardAutoRunLabel(b))
		fmt.Printf("  github project:     %s\n", boardProjectLabel(b))
		fmt.Printf("  issues:             %s\n", boardIssuesLabel(b))
	})
}

func newBoardCreateCmd() *cobra.Command {
	var target boardTarget
	var b protocol.Board
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Add a board to a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(args[0]) == "" {
				return errors.New("a board needs a name")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				projectID, err := target.project(ctx, cl)
				if err != nil {
					return err
				}
				b.Provider = strings.ToLower(strings.TrimSpace(b.Provider))
				if err := checkBoardChoice(ctx, cl, projectID, cmdutil.ProviderChoice{Model: b.Model, Mode: b.ModeID, Thinking: b.ThinkingOptionID}, b.Provider); err != nil {
					return err
				}
				b.ProjectID, b.Name = projectID, args[0]
				saved, err := cl.UpsertBoard(ctx, b)
				if err != nil {
					return err
				}
				printBoard(saved)
				return nil
			})
		},
	}
	target.bindProject(cmd)
	bindBoardSettings(cmd.Flags(), &b)
	return cmd
}

// checkBoardChoice refuses a provider the daemon does not have, and a model, mode or thinking level that the provider does not have in the project. provider is the one the command was given; without it the rest is for the first of fallbacks named, or else for the daemon's default provider. The board keeps what it is given, and only the session of a card would show the mistake.
func checkBoardChoice(ctx context.Context, cl *client.Client, projectID string, choice cmdutil.ProviderChoice, provider string, fallbacks ...string) error {
	if provider == "" && choice.Model == "" && choice.Mode == "" && choice.Thinking == "" {
		return nil
	}
	id := cmdutil.FirstNonEmpty(append([]string{provider}, fallbacks...)...)
	if id == "" {
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			return err
		}
		if id = cfg.DefaultProvider; id == "" {
			return nil
		}
	}
	p, err := cmdutil.FindProvider(ctx, cl, id)
	if err != nil {
		return err
	}
	if choice.Dir, err = projectDir(ctx, cl, projectID); err != nil {
		return err
	}
	_, err = cmdutil.CheckProviderChoice(ctx, cl, p, choice)
	return err
}

// providerChange resolves a provider setting before and after a change, where an empty one stands for the next of fallbacks and at last for the daemon's default provider. It returns the new provider, and "" when the change leaves the same one.
func providerChange(ctx context.Context, cl *client.Client, before, after string, fallbacks ...string) (string, error) {
	resolve := func(id string) (string, error) {
		if id = cmdutil.FirstNonEmpty(append([]string{id}, fallbacks...)...); id != "" {
			return id, nil
		}
		cfg, err := cl.GetDaemonConfig(ctx)
		return cfg.DefaultProvider, err
	}
	if before == after {
		return "", nil
	}
	old, err := resolve(before)
	if err != nil {
		return "", err
	}
	now, err := resolve(after)
	if err != nil || strings.EqualFold(old, now) {
		return "", err
	}
	return now, nil
}

// modeOnProvider returns mode, or "" when the provider does not offer it.
func modeOnProvider(ctx context.Context, cl *client.Client, provider, mode string) (string, error) {
	p, err := cmdutil.FindProvider(ctx, cl, provider)
	if err != nil {
		return "", err
	}
	if len(p.Modes) > 0 && protocol.ResolveSessionMode(p.Modes, mode) == "" {
		return "", nil
	}
	return mode, nil
}

func newBoardSetCmd() *cobra.Command {
	var target boardTarget
	var want protocol.Board
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Rename a board or change the session settings its cards start with",
		Long:  "Rename a board or change the session settings its cards start with. Only the flags given change; pass an empty value to clear one. Another provider also clears the model and thinking level, and a mode it does not have, unless they are given too; the cards that have not started and name no provider of their own lose theirs as well. Use `kaji board autorun` for auto-run and its pause hours.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			if !slices.ContainsFunc([]string{"name", "provider", "model", "mode", "thinking", "base-branch", "archive-on-accept"}, changed) {
				return errors.New("nothing to change; pass --name, --provider, --model, --mode, --thinking, --base-branch or --archive-on-accept")
			}
			if changed("name") && strings.TrimSpace(want.Name) == "" {
				return errors.New("--name must not be empty")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := target.board(ctx, cl)
				if err != nil {
					return err
				}
				before := b.Provider
				want.Provider = strings.ToLower(strings.TrimSpace(want.Provider))
				for flag, apply := range map[string]func(){
					"name":              func() { b.Name = want.Name },
					"provider":          func() { b.Provider = want.Provider },
					"model":             func() { b.Model = want.Model },
					"mode":              func() { b.ModeID = want.ModeID },
					"thinking":          func() { b.ThinkingOptionID = want.ThinkingOptionID },
					"base-branch":       func() { b.BaseBranch = want.BaseBranch },
					"archive-on-accept": func() { b.ArchiveOnAccept = want.ArchiveOnAccept },
				} {
					if changed(flag) {
						apply()
					}
				}
				provider, err := providerChange(ctx, cl, before, b.Provider)
				if err != nil {
					return err
				}
				if provider != "" {
					// Models and thinking levels belong to a provider.
					if !changed("model") {
						b.Model = ""
					}
					if !changed("thinking") {
						b.ThinkingOptionID = ""
					}
					if !changed("mode") {
						if b.ModeID, err = modeOnProvider(ctx, cl, provider, b.ModeID); err != nil {
							return err
						}
					}
				}
				// The flags left out are empty in want.
				if err := checkBoardChoice(ctx, cl, b.ProjectID, cmdutil.ProviderChoice{Model: want.Model, Mode: want.ModeID, Thinking: want.ThinkingOptionID, CurrentModel: b.Model}, want.Provider, b.Provider); err != nil {
					return err
				}
				saved, err := cl.UpsertBoard(ctx, b)
				if err != nil {
					return err
				}
				printBoard(saved)
				return nil
			})
		},
	}
	target.bind(cmd)
	cmd.Flags().StringVar(&want.Name, "name", "", "New board name")
	bindBoardSettings(cmd.Flags(), &want)
	return cmd
}

func newBoardDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <board>",
		Aliases: []string{"rm"},
		Short:   "Delete a board and its cards; the cards' workspaces and sessions stay",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ListBoardCards(ctx, args[0])
				if err != nil {
					return err
				}
				if err := cl.DeleteBoard(ctx, res.Board.ID); err != nil {
					return err
				}
				cmdutil.PrintDone("deleted", res.Board.ID, fmt.Sprintf("Deleted board %s (%s) with %d card(s)", res.Board.Name, res.Board.ID, len(res.Cards)))
				return nil
			})
		},
	}
}

// card finds a card on --board, else on any board of the project.
func (t boardTarget) card(ctx context.Context, cl *client.Client, cardID string) (protocol.Board, protocol.BoardCard, []protocol.BoardCard, error) {
	boardIDs := []string{t.boardID}
	if boardIDs[0] == "" {
		projectID, err := t.project(ctx, cl)
		if err != nil {
			return protocol.Board{}, protocol.BoardCard{}, nil, err
		}
		list, err := cl.ListBoards(ctx, projectID)
		if err != nil {
			return protocol.Board{}, protocol.BoardCard{}, nil, err
		}
		boardIDs = boardIDs[:0]
		for _, b := range list {
			boardIDs = append(boardIDs, b.ID)
		}
	}
	if len(boardIDs) == 0 {
		return protocol.Board{}, protocol.BoardCard{}, nil, fmt.Errorf("card %s is not on this project's boards; pass the --project or --board it belongs to", cardID)
	}
	if len(boardIDs) == 1 {
		res, err := cl.ListBoardCards(ctx, boardIDs[0])
		if err != nil {
			return protocol.Board{}, protocol.BoardCard{}, nil, err
		}
		for _, c := range res.Cards {
			if c.ID == cardID {
				return res.Board, c, res.Cards, nil
			}
		}
		return protocol.Board{}, protocol.BoardCard{}, nil, fmt.Errorf("card %s is not on this project's boards; pass the --project or --board it belongs to", cardID)
	}
	type boardResult struct {
		res protocol.BoardCardListResponse
		err error
	}
	results := make([]boardResult, len(boardIDs))
	workers := min(len(boardIDs), 8)
	jobs := make(chan int, len(boardIDs))
	for i := range boardIDs {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				res, err := cl.ListBoardCards(ctx, boardIDs[idx])
				results[idx] = boardResult{res: res, err: err}
			}
		}()
	}
	wg.Wait()
	for _, r := range results {
		if r.err != nil {
			return protocol.Board{}, protocol.BoardCard{}, nil, r.err
		}
		for _, c := range r.res.Cards {
			if c.ID == cardID {
				return r.res.Board, c, r.res.Cards, nil
			}
		}
	}
	return protocol.Board{}, protocol.BoardCard{}, nil, fmt.Errorf("card %s is not on this project's boards; pass the --project or --board it belongs to", cardID)
}

func newBoardShowCmd() *cobra.Command {
	var target boardTarget
	cmd := &cobra.Command{
		Use:   "show <card>",
		Short: "Show one card with its whole prompt and its session's last words",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				b, c, _, err := target.card(ctx, cl, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(c, func() { printBoardCardDetail(b, c) })
				return nil
			})
		},
	}
	target.bind(cmd)
	return cmd
}

func printBoardCardDetail(b protocol.Board, c protocol.BoardCard) {
	state := string(c.Status)
	if c.NeedsYou {
		state += " (needs you)"
	}
	fmt.Printf("%s (%s)\n", c.Title, c.ID)
	fmt.Printf("  board:      %s\n", c.BoardID)
	fmt.Printf("  status:     %s\n", state)
	for _, row := range [][2]string{{"provider", c.Provider}, {"model", c.Model}, {"mode", c.ModeID}, {"workspace", c.WorkspaceID}, {"session", c.SessionID}, {"error", c.Error}} {
		if row[1] != "" {
			fmt.Printf("  %-11s %s\n", row[0]+":", row[1])
		}
	}
	for _, row := range []struct {
		label string
		at    *time.Time
	}{{"started", c.StartedAt}, {"finished", c.FinishedAt}} {
		if row.at != nil {
			fmt.Printf("  %-11s %s\n", row.label+":", row.at.Local().Format(time.DateTime))
		}
	}
	if len(c.Attachments) > 0 {
		fmt.Printf("  attachments: %d\n", len(c.Attachments))
	}
	if c.Issue != nil {
		issue := cmdutil.FirstNonEmpty(c.Issue.URL, c.Issue.Ref())
		switch {
		case c.Issue.Closing:
			issue += ", which is about to be closed"
		case b.ClosesIssue(c) && c.Status != protocol.BoardDone:
			issue += ", which is closed when the card is done"
		}
		fmt.Printf("  %-11s %s\n", "issue:", issue)
	}
	if c.Item != nil {
		fmt.Printf("  %-11s %s\n", "project:", cmdutil.FirstNonEmpty(c.Item.Status, "no status"))
	}
	if c.ByHand {
		fmt.Printf("  %-11s %s\n", "auto-run:", "leaves this card to you")
	}
	if c.Prompt != "" {
		fmt.Printf("\nPrompt:\n%s\n", c.Prompt)
	}
	if c.LastMessage != "" {
		fmt.Printf("\nLast message:\n%s\n", c.LastMessage)
	}
}

func newBoardEditCmd() *cobra.Command {
	var target boardTarget
	var want protocol.BoardCard
	var attach cmdutil.AttachFlags
	var clearAttachments bool
	cmd := &cobra.Command{
		Use:   "edit <card>",
		Short: "Change a card's title, prompt, attachments or session settings",
		Long:  "Change a card's title, prompt, attachments or session settings. Only the flags given change; an empty --provider, --model or --mode goes back to the board's. Another provider also clears the card's model, and a mode it does not have, unless they are given too. --image and --file add to what is attached, or replace it together with --clear-attachments.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			if !slices.ContainsFunc([]string{"title", "prompt", "provider", "model", "mode", "image", "file", "clear-attachments"}, changed) {
				return errors.New("nothing to change; pass --title, --prompt, --provider, --model, --mode, --image, --file or --clear-attachments")
			}
			files, err := attach.Read()
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout+cmdutil.UploadTimeout(files), func(ctx context.Context, cl *client.Client) error {
				board, c, _, err := target.card(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if changed("title") {
					c.Title = want.Title
				}
				if changed("prompt") {
					c.Prompt = want.Prompt
				}
				provider := ""
				want.Provider = strings.ToLower(strings.TrimSpace(want.Provider))
				if changed("provider") {
					if provider, err = providerChange(ctx, cl, c.Provider, want.Provider, board.Provider); err != nil {
						return err
					}
					c.Provider = want.Provider
				}
				if changed("model") {
					c.Model = want.Model
				}
				if changed("mode") {
					c.ModeID = want.ModeID
				}
				if provider != "" {
					// Models belong to a provider.
					if !changed("model") {
						c.Model = ""
					}
					if !changed("mode") {
						if c.ModeID, err = modeOnProvider(ctx, cl, provider, c.ModeID); err != nil {
							return err
						}
					}
				}
				if err := checkBoardChoice(ctx, cl, board.ProjectID, cmdutil.ProviderChoice{Model: want.Model, Mode: want.ModeID}, want.Provider, c.Provider, board.Provider); err != nil {
					return err
				}
				if clearAttachments {
					c.Attachments = nil
				}
				if len(files) > 0 {
					added, err := attachToBoard(ctx, cl, board, files)
					if err != nil {
						return err
					}
					c.Attachments = append(c.Attachments, added...)
				}
				saved, err := cl.UpsertBoardCard(ctx, c)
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
	f.StringVar(&want.Title, "title", "", "New title")
	f.StringVar(&want.Prompt, "prompt", "", "What the card's session is asked to do (empty: the title)")
	f.StringVar(&want.Provider, "provider", "", "Agent provider for this card")
	f.StringVar(&want.Model, "model", "", "Model for this card")
	f.StringVar(&want.ModeID, "mode", "", "Session mode for this card")
	attach.Bind(f)
	f.BoolVar(&clearAttachments, "clear-attachments", false, "Take off what is attached to the card")
	return cmd
}

func newBoardMoveCmd() *cobra.Command {
	var target boardTarget
	var top bool
	var before, after string
	cmd := &cobra.Command{
		Use:   "move <card> <todo|in_progress|review|done>",
		Short: "Move a card to a column, at its bottom unless a position is given",
		Long:  "Move a card to a column, at its bottom unless a position is given. The top of To do is what auto-run starts next. A card that has not started cannot be moved to in progress; use `kaji board start`.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			status, err := protocol.ParseBoardCardStatus(args[1])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				req := protocol.BoardCardMoveRequest{CardID: args[0], Status: status}
				position := top || before != "" || after != ""
				var cards []protocol.BoardCard
				if position || target != (boardTarget{}) {
					if _, _, cards, err = target.card(ctx, cl, args[0]); err != nil {
						return err
					}
				}
				if position {
					order, err := boardMoveOrder(cards, args[0], status, before, after)
					if err != nil {
						return err
					}
					req.Order = &order
				}
				saved, err := cl.MoveBoardCard(ctx, req)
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
	f.BoolVar(&top, "top", false, "Put the card at the top of the column")
	refVar(f, &before, "before", "Put the card right above this card of the column")
	refVar(f, &after, "after", "Put the card right below this card of the column")
	cmd.MarkFlagsMutuallyExclusive("top", "before", "after")
	return cmd
}

// boardMoveOrder is the Order that puts cardID above before, below after, or on top of the column when neither is given.
func boardMoveOrder(cards []protocol.BoardCard, cardID string, status protocol.WorkspaceBoardStatus, before, after string) (float64, error) {
	var column []protocol.BoardCard
	for _, c := range cards {
		if c.Status == status && c.ID != cardID {
			column = append(column, c)
		}
	}
	slices.SortStableFunc(column, func(a, b protocol.BoardCard) int {
		switch {
		case a.Order < b.Order:
			return -1
		case a.Order > b.Order:
			return 1
		}
		return 0
	})
	at := 0
	if ref := cmdutil.FirstNonEmpty(before, after); ref != "" {
		at = slices.IndexFunc(column, func(c protocol.BoardCard) bool { return c.ID == ref })
		if at < 0 {
			return 0, fmt.Errorf("card %s is not in the board's %s column", ref, status)
		}
		if after != "" {
			at++
		}
	}
	var prev, next *float64
	if at > 0 {
		prev = &column[at-1].Order
	}
	if at < len(column) {
		next = &column[at].Order
	}
	return protocol.BoardOrderBetween(prev, next), nil
}

func newBoardDeleteCardCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete-card <card>",
		Aliases: []string{"rm-card"},
		Short:   "Delete a card; its workspace and session stay",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeleteBoardCard(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintDone("deleted", args[0], "Deleted card "+args[0])
				return nil
			})
		},
	}
}
