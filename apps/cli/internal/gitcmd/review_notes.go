//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const workspaceFlagHelp = "Workspace ID (default: $KAJI_WORKSPACE_ID, else the workspace holding the current directory)"

// noteLocation renders a note's file and lines, counted from 1.
func noteLocation(n protocol.ReviewNote) string {
	loc := fmt.Sprintf("%s:%d", n.File, n.StartLine+1)
	if n.EndLine > n.StartLine {
		loc = fmt.Sprintf("%s:%d-%d", n.File, n.StartLine+1, n.EndLine+1)
	}
	if n.OnOldSide() {
		loc += " (removed)"
	}
	return loc
}

func newReviewListCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List a workspace's reviews, newest first",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cmdutil.ResolveCurrentWorkspace(ctx, cl, workspaceID)
				if err != nil {
					return err
				}
				runs, err := cl.ListReviews(ctx, ws.ID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(runs, func() {
					rows := make([][]string, len(runs))
					for i, r := range runs {
						findings := fmt.Sprintf("%dE %dW %dI", r.Findings.Errors, r.Findings.Warnings, r.Findings.Infos)
						rows[i] = []string{r.ID, string(r.Status), cmdutil.OrDash(string(r.Verdict)), findings, cmdutil.OrDash(reviewHandled(r)), r.SessionID, string(r.Scope), r.CreatedAt.Local().Format("2006-01-02 15:04")}
					}
					cmdutil.PrintTable([]string{"REVIEW", "STATUS", "VERDICT", "FINDINGS", "HANDLED", "SESSION", "SCOPE", "CREATED"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", workspaceFlagHelp)
	return cmd
}

// reviewHandled says what became of a review's findings.
func reviewHandled(r protocol.ReviewRun) string {
	var parts []string
	switch {
	case !r.SentAt.IsZero():
		parts = append(parts, "sent")
	case r.SendPending:
		parts = append(parts, "waiting to send")
	}
	if r.Acknowledged {
		parts = append(parts, "acknowledged")
	}
	return strings.Join(parts, ", ")
}

func newReviewSendCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "send <review-id>",
		Short: "Send a finished review's open findings to the session it reviewed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				run, err := cl.SendReview(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(run, func() {
					if run.SendPending {
						fmt.Printf("The findings of %s go to %s once it is idle\n", run.ID, run.SessionID)
						return
					}
					fmt.Printf("Sent the findings of %s to %s\n", run.ID, run.SessionID)
				})
				return nil
			})
		},
	}
}

func newReviewAckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ack <review-id>",
		Short: "Acknowledge a finished review: dismiss it and archive its reviewer; its notes stay",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				run, err := cl.AcknowledgeReview(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(run, func() { fmt.Printf("Acknowledged %s\n", run.ID) })
				return nil
			})
		},
	}
}

func newReviewNoteCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{Use: "note", Aliases: []string{"notes"}, Short: "Read and write the notes on a workspace's diff, a reviewer's findings included"}
	cmd.PersistentFlags().StringVar(&workspaceID, "workspace", "", workspaceFlagHelp)

	// withNotes hands fn the workspace and its notes, moved to where their lines are now.
	withNotes := func(fn func(ctx context.Context, cl *client.Client, ws protocol.Workspace, notes []protocol.ReviewNote) error) error {
		return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
			ws, err := cmdutil.ResolveCurrentWorkspace(ctx, cl, workspaceID)
			if err != nil {
				return err
			}
			update, err := cl.ListReviewNotes(ctx, ws.ID)
			if err != nil {
				return err
			}
			return fn(ctx, cl, ws, update.Notes)
		})
	}

	var all bool
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List the open notes, or all with --all",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withNotes(func(ctx context.Context, cl *client.Client, ws protocol.Workspace, notes []protocol.ReviewNote) error {
				shown := []protocol.ReviewNote{}
				for _, n := range notes {
					if all || !n.Resolved {
						shown = append(shown, n)
					}
				}
				cmdutil.PrintOutput(shown, func() {
					rows := make([][]string, len(shown))
					for i, n := range shown {
						rows[i] = []string{n.ID, noteLocation(n), cmdutil.OrDash(noteState(n)), cmdutil.OrDash(string(n.Severity)), cmdutil.OneLine(n.Body, 80)}
					}
					cmdutil.PrintTable([]string{"NOTE", "LOCATION", "STATE", "SEVERITY", "TEXT"}, rows)
				})
				return nil
			})
		},
	}
	lsCmd.Flags().BoolVarP(&all, "all", "a", false, "Include resolved notes")

	var addBody bodyFlags
	var old bool
	addCmd := &cobra.Command{
		Use:     "add <path:line[-end]>",
		Short:   "Add a note on lines of a file, relative to the workspace and counted from 1",
		Example: "  kaji review note add main.go:42 --body \"Close the file\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			file, start, end, err := parseLocation(args[0])
			if err != nil {
				return err
			}
			file = path.Clean(file)
			text, err := noteText(cmd, &addBody)
			if err != nil {
				return err
			}
			return withNotes(func(ctx context.Context, cl *client.Client, ws protocol.Workspace, _ []protocol.ReviewNote) error {
				name, err := rootFileName(ctx, cl, ws, file)
				if err != nil {
					return err
				}
				note := protocol.ReviewNote{ID: "rn-" + uuid.NewString()[:12], File: name, StartLine: start - 1, EndLine: end - 1, Side: protocol.ReviewNoteSideNew, Body: text}
				content, err := noteFileContent(ctx, cl, ws, file, name, old)
				if err != nil {
					return err
				}
				if old {
					note.Side = protocol.ReviewNoteSideOld
				}
				if lines := strings.Count(strings.TrimSuffix(content, "\n"), "\n") + 1; end > lines {
					return fmt.Errorf("%s has only %d lines", file, lines)
				}
				note.AnchorText = protocol.ReviewNoteAnchor(content, note.StartLine, note.EndLine)
				update, err := cl.UpsertReviewNotes(ctx, ws.ID, []protocol.ReviewNote{note})
				if err != nil {
					return err
				}
				return printSavedNote(update, note.ID, "Added")
			})
		},
	}
	addBody.register(addCmd, "Text of the note")
	addCmd.Flags().BoolVar(&old, "old", false, "The lines are those the diff against the base branch removed or replaced")

	var editBody bodyFlags
	editCmd := &cobra.Command{
		Use:   "edit <note-id>",
		Short: "Replace a note's text",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := noteText(cmd, &editBody)
			if err != nil {
				return err
			}
			return withNotes(func(ctx context.Context, cl *client.Client, ws protocol.Workspace, notes []protocol.ReviewNote) error {
				found, err := pickNotes(notes, args)
				if err != nil {
					return err
				}
				note := found[0]
				note.Body = text
				update, err := cl.UpsertReviewNotes(ctx, ws.ID, []protocol.ReviewNote{note})
				if err != nil {
					return err
				}
				return printSavedNote(update, note.ID, "Changed")
			})
		},
	}
	editBody.register(editCmd, "New text of the note")

	resolve := func(use, short, done string, resolved bool) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <note-id>...",
			Short: short,
			Args:  cobra.MinimumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return withNotes(func(ctx context.Context, cl *client.Client, ws protocol.Workspace, notes []protocol.ReviewNote) error {
					found, err := pickNotes(notes, args)
					if err != nil {
						return err
					}
					if _, err := cl.ResolveReviewNotes(ctx, ws.ID, noteIDs(found), resolved); err != nil {
						return err
					}
					printNoteAction(done, found)
					return nil
				})
			},
		}
	}

	var rmAll, yes bool
	rmCmd := &cobra.Command{
		Use:   "rm <note-id>...",
		Short: "Delete notes, or every note of the workspace with --all after a confirmation",
		RunE: func(cmd *cobra.Command, args []string) error {
			if rmAll == (len(args) > 0) {
				return errors.New("name the notes, or pass --all alone")
			}
			remove := func(ctx context.Context, cl *client.Client, workspaceID string, notes []protocol.ReviewNote) error {
				if len(notes) > 0 {
					if _, err := cl.DeleteReviewNotes(ctx, workspaceID, noteIDs(notes), false); err != nil {
						return err
					}
				}
				printNoteAction("deleted", notes)
				return nil
			}
			var unconfirmed []protocol.ReviewNote
			err := withNotes(func(ctx context.Context, cl *client.Client, ws protocol.Workspace, notes []protocol.ReviewNote) error {
				if rmAll && !yes && len(notes) > 0 {
					unconfirmed = notes
					return nil
				}
				if !rmAll {
					var err error
					if notes, err = pickNotes(notes, args); err != nil {
						return err
					}
				}
				return remove(ctx, cl, ws.ID, notes)
			})
			if err != nil || len(unconfirmed) == 0 {
				return err
			}
			// The confirmation waits for a person, so the connection is opened again after it.
			id := unconfirmed[0].WorkspaceID
			if !cmdutil.Confirm(fmt.Sprintf("Delete every note of %s (%d)?", id, len(unconfirmed))) {
				return errors.New("delete canceled")
			}
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				return remove(ctx, cl, id, unconfirmed)
			})
		},
	}
	rmCmd.Flags().BoolVar(&rmAll, "all", false, "Delete every note of the workspace")
	rmCmd.Flags().BoolVarP(&yes, "yes", "y", false, "Delete without asking for confirmation")

	var sessionID string
	sendCmd := &cobra.Command{
		Use:   "send [note-id...]",
		Short: "Send notes to a session as one message, every open note when none is named, without waiting for its reply",
		RunE: func(cmd *cobra.Command, args []string) error {
			if sessionID == "" {
				return errors.New("--session is required")
			}
			return withNotes(func(ctx context.Context, cl *client.Client, ws protocol.Workspace, notes []protocol.ReviewNote) error {
				ag, err := cmdutil.ResolveSession(ctx, cl, sessionID)
				if err != nil {
					return err
				}
				if ag.WorkspaceID != ws.ID {
					return fmt.Errorf("session %s is not in workspace %s", ag.ID, ws.ID)
				}
				var found []protocol.ReviewNote
				if len(args) > 0 {
					if found, err = pickNotes(notes, args); err != nil {
						return err
					}
				} else {
					for _, n := range notes {
						if !n.Resolved {
							found = append(found, n)
						}
					}
				}
				if len(found) == 0 {
					return fmt.Errorf("workspace %s has no open notes", ws.ID)
				}
				st, err := cl.CheckoutStatus(ctx, ws.Cwd, ws.BaseBranch)
				if err != nil {
					return err
				}
				contents := map[string]string{}
				for _, n := range found {
					if _, ok := contents[n.File]; ok || n.OnOldSide() || n.Outdated {
						continue
					}
					dir, name, ok := placeRootFile(ws.Cwd, st.Dir, n.File)
					if !ok {
						continue
					}
					// Without the lines around it the note still reads, so a file that cannot be read is no reason to fail.
					if res, err := cl.ReadFile(ctx, dir, name); err == nil && !res.Binary {
						contents[n.File] = res.Content
					}
				}
				prompt := protocol.ReviewCommentsPrompt("Please address these inline code review comments:", found, contents)
				if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: prompt, SourceSessionID: cmdutil.ResolveCallerSessionID(ctx, cl)}); err != nil {
					return err
				}
				if _, err := cl.MarkReviewNotesSent(ctx, ws.ID, noteIDs(found)); err != nil {
					return fmt.Errorf("sent to %s, but the notes could not be marked as sent: %w", ag.ID, err)
				}
				cmdutil.PrintOutput(map[string]any{"action": "sent", "sessionId": ag.ID, "notes": noteIDs(found)}, func() { fmt.Printf("Sent %d notes to %s\n", len(found), ag.ID) })
				return nil
			})
		},
	}
	sendCmd.Flags().StringVar(&sessionID, "session", "", "Session of the workspace that gets the notes")

	cmd.AddCommand(lsCmd, addCmd, editCmd,
		resolve("resolve", "Mark notes as resolved", "resolved", true),
		resolve("reopen", "Reopen resolved notes", "reopened", false),
		rmCmd, sendCmd)
	return cmd
}

func noteText(cmd *cobra.Command, body *bodyFlags) (string, error) {
	text, err := body.read(cmd)
	if err == nil && strings.TrimSpace(text) == "" {
		err = errors.New("the note is empty, pass --body or --body-file")
	}
	return text, err
}

// rootFileName is how the diff and the notes on it name a file of the workspace: from the repository root, which can be above the workspace.
func rootFileName(ctx context.Context, cl *client.Client, ws protocol.Workspace, file string) (string, error) {
	st, err := cl.CheckoutStatus(ctx, ws.Cwd, ws.BaseBranch)
	if err != nil {
		return "", err
	}
	name, inside := strings.CutPrefix(file, slashed(ws.Cwd)+"/")
	if !inside && (path.IsAbs(file) || filepath.IsAbs(file)) {
		// The daemon knows the links in the path.
		return file, nil
	}
	return path.Join(st.Dir, name), nil
}

// placeRootFile finds the directory and the name to read a file by that is named from the repository root, for a workspace at cwd that is dir below that root.
func placeRootFile(cwd, dir, file string) (in, name string, ok bool) {
	if dir == "" {
		return cwd, file, true
	}
	if name, ok := strings.CutPrefix(file, dir+"/"); ok {
		return cwd, name, true
	}
	root, ok := strings.CutSuffix(slashed(cwd), "/"+dir)
	return root, file, ok
}

func slashed(dir string) string { return path.Clean(strings.ReplaceAll(dir, "\\", "/")) }

// noteFileContent reads the side of a file a note is written on: the file as it is now, or as it was before the workspace's changes. file names it for the workspace and name for the diff.
func noteFileContent(ctx context.Context, cl *client.Client, ws protocol.Workspace, file, name string, old bool) (string, error) {
	if !old {
		res, err := cl.ReadFile(ctx, ws.Cwd, file)
		if err != nil {
			return "", err
		}
		if res.Binary {
			return "", fmt.Errorf("%s is binary", file)
		}
		return res.Content, nil
	}
	resp, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: ws.Cwd, Mode: protocol.DiffModeAll, BaseRef: ws.BaseBranch, Paths: []string{name}, LoadGenerated: true})
	if err != nil {
		return "", err
	}
	for _, f := range resp.Files {
		if f.Path == name && f.OldContent != "" {
			return f.OldContent, nil
		}
	}
	return "", fmt.Errorf("the workspace's diff has no old side of %s", file)
}

// pickNotes finds the notes named by ID or a unique start of it. The daemon ignores IDs it does not know, which would read as success.
func pickNotes(notes []protocol.ReviewNote, refs []string) ([]protocol.ReviewNote, error) {
	var out []protocol.ReviewNote
	for _, ref := range refs {
		var found []protocol.ReviewNote
		for _, n := range notes {
			if n.ID == ref {
				found = []protocol.ReviewNote{n}
				break
			}
			if ref != "" && strings.HasPrefix(strings.TrimPrefix(n.ID, "rn-"), strings.TrimPrefix(ref, "rn-")) {
				found = append(found, n)
			}
		}
		switch len(found) {
		case 0:
			return nil, fmt.Errorf("note not found: %s", ref)
		case 1:
			if !slices.ContainsFunc(out, func(n protocol.ReviewNote) bool { return n.ID == found[0].ID }) {
				out = append(out, found[0])
			}
		default:
			return nil, fmt.Errorf("note %q is ambiguous: %s", ref, strings.Join(noteIDs(found), ", "))
		}
	}
	return out, nil
}

func noteIDs(notes []protocol.ReviewNote) []string {
	ids := make([]string, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
	}
	return ids
}

func noteState(n protocol.ReviewNote) string {
	var parts []string
	if n.Resolved {
		parts = append(parts, "resolved")
	}
	if n.Outdated {
		parts = append(parts, "outdated")
	}
	if !n.SentAt.IsZero() {
		parts = append(parts, "sent")
	}
	return strings.Join(parts, ", ")
}

func printSavedNote(update protocol.ReviewNotesUpdate, id, verb string) error {
	for _, n := range update.Notes {
		if n.ID == id {
			cmdutil.PrintOutput(n, func() { fmt.Printf("%s %s on %s\n", verb, n.ID, noteLocation(n)) })
			return nil
		}
	}
	return fmt.Errorf("note %s was not saved", id)
}

func printNoteAction(action string, notes []protocol.ReviewNote) {
	cmdutil.PrintOutput(map[string]any{"action": action, "notes": noteIDs(notes)}, func() {
		fmt.Printf("%s%s %d notes\n", strings.ToUpper(action[:1]), action[1:], len(notes))
	})
}
