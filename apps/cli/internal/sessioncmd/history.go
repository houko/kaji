//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSessionPromptsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "prompts <session-id>",
		Short: "List the prompts sent to a session with their timeline positions, which rewind --to and fork --at take",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				res, err := cl.ListTimelinePrompts(ctx, a.ID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res.Prompts, func() {
					if len(res.Prompts) == 0 {
						fmt.Println("No prompts yet.")
						return
					}
					rows := make([][]string, len(res.Prompts))
					for i, p := range res.Prompts {
						rows[i] = []string{strconv.FormatInt(p.Seq, 10), p.Timestamp.Local().Format("2006-01-02 15:04:05"), p.Preview}
					}
					cmdutil.PrintTable([]string{"POSITION", "SENT", "PROMPT"}, rows)
				})
				return nil
			})
		},
	}
}

// errNotAPrompt refuses a position given with flag that no prompt of the session has.
func errNotAPrompt(flag string) error {
	return fmt.Errorf("--%s must be a position listed by kaji session prompts%s", flag, cmdutil.OnArg())
}

func newSessionRewindCmd() *cobra.Command {
	var to int64
	var mode string
	var yes, dryRun bool
	cmd := &cobra.Command{
		Use:   "rewind <session-id> --to <position>",
		Short: "Take a session back to an earlier prompt: its conversation, the files of its directory, or both",
		Long:  "Take a session back to an earlier point, stopping its running turn. Rewinding the conversation at a prompt removes that prompt and everything after it. Rewinding files restores the Git checkpoint Kaji took when that turn started, which also undoes later changes made by others in the directory and leaves files created since in place; --dry-run lists the files it would change. Positions come from kaji session prompts.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.Contains([]string{"conversation", "files", "both"}, mode) {
				return fmt.Errorf("unknown --mode %q (use conversation, files or both)", mode)
			}
			if to <= 0 {
				return errNotAPrompt("to")
			}
			var a protocol.SessionSnapshot
			var prompt protocol.TimelinePrompt
			var preview *protocol.RewindPreview
			err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				var err error
				if a, err = cmdutil.ResolveSession(ctx, cl, args[0]); err != nil {
					return err
				}
				// The daemon also goes back to a reply, which the app offers beside each one, so a mistyped position has to be caught here.
				res, err := cl.ListTimelinePrompts(ctx, a.ID)
				if err != nil {
					return err
				}
				i := slices.IndexFunc(res.Prompts, func(p protocol.TimelinePrompt) bool { return p.Seq == to })
				if i < 0 {
					return errNotAPrompt("to")
				}
				prompt = res.Prompts[i]
				if !dryRun && (yes || mode == "conversation") {
					return nil
				}
				p, err := cl.RewindPreview(ctx, a.ID, to)
				if err == nil {
					preview = &p
				} else if dryRun {
					return err
				}
				return nil
			})
			if err != nil {
				return err
			}
			if preview != nil && preview.Unavailable != "" {
				return errFilesStay(preview.Unavailable)
			}
			if dryRun {
				printRewindPreview(a, *preview)
				return nil
			}
			// The question waits for a person, so the connection is opened again after it.
			if !yes && !cmdutil.Confirm(rewindQuestion(a, prompt, mode, preview)) {
				return errors.New("rewind canceled (pass --yes to skip the question)")
			}
			// The daemon gives the provider a minute and a half and git two minutes, and its answer has to arrive.
			return cmdutil.WithClient(5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				a, err := cl.RewindSession(ctx, protocol.RewindSessionRequest{SessionID: a.ID, ToSequence: to, RewindFiles: mode != "conversation", Mode: mode})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"sessionId": a.ID, "status": "rewound", "mode": mode, "to": to}, func() {
					fmt.Printf("Rewound %s to %d (%s)\n", a.ID, to, mode)
				})
				return nil
			})
		},
	}
	cmd.Flags().Int64Var(&to, "to", 0, "Timeline position to go back to")
	cmd.Flags().StringVar(&mode, "mode", "conversation", "What to rewind: conversation, files or both")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Rewind without asking for confirmation")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "List the files that going back would change, and change nothing")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

// errFilesStay says why the files cannot go back to a prompt.
func errFilesStay(reason string) error {
	if reason == protocol.RewindInsideTurn {
		return errors.New("this prompt was sent into a running turn, and files can only go back to the start of one: rewind to the prompt that started the turn, or use --mode conversation")
	}
	return errors.New("there is no file checkpoint for this prompt: use --mode conversation")
}

func rewindQuestion(a protocol.SessionSnapshot, to protocol.TimelinePrompt, mode string, preview *protocol.RewindPreview) string {
	files := "overwrites the files in " + a.Cwd
	if preview != nil {
		files = rewindFilesSummary(a, *preview)
	}
	what := map[string]string{
		"conversation": "This removes the conversation from there on.",
		"files":        "This " + files + ".",
		"both":         "This removes the conversation from there on and " + files + ".",
	}[mode]
	return fmt.Sprintf("Rewind %s (%s) to before %q? %s", a.ID, cmdutil.OrDash(a.Title), to.Preview, what)
}

// rewindFilesSummary says what going back does to the files, naming the first few.
func rewindFilesSummary(a protocol.SessionSnapshot, p protocol.RewindPreview) string {
	out := "changes no file in " + a.Cwd
	if p.FileCount > 0 {
		names := make([]string, 0, 4)
		for _, f := range p.Files[:min(len(p.Files), 3)] {
			names = append(names, f.Path)
		}
		if more := p.FileCount - len(names); more > 0 {
			names = append(names, fmt.Sprintf("%d more", more))
		}
		out = fmt.Sprintf("overwrites %s in %s (%s)", countFiles(p.FileCount), a.Cwd, strings.Join(names, ", "))
	}
	if p.Kept > 0 {
		out += fmt.Sprintf(" and leaves %s created since in place", countFiles(p.Kept))
	}
	return out
}

func countFiles(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

func printRewindPreview(a protocol.SessionSnapshot, p protocol.RewindPreview) {
	cmdutil.PrintOutput(p, func() {
		if len(p.Files) > 0 {
			rows := make([][]string, len(p.Files))
			for i, f := range p.Files {
				change := fmt.Sprintf("+%d -%d", f.Additions, f.Deletions)
				if f.Binary {
					change = "binary"
				}
				if f.Restored {
					change += " (comes back)"
				}
				rows[i] = []string{f.Path, change}
			}
			cmdutil.PrintTable([]string{"FILE", "CHANGE"}, rows)
		}
		fmt.Printf("Going back %s.\n", rewindFilesSummary(a, p))
	})
}

func newSessionForkCmd() *cobra.Command {
	var at int64
	var title string
	cmd := &cobra.Command{
		Use:   "fork <session-id>",
		Short: "Start a second session that continues from a copy of a session's conversation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("at") && at <= 0 {
				return errNotAPrompt("at")
			}
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				forked, err := cl.ForkSession(ctx, protocol.ForkSessionRequest{SessionID: a.ID, AtSequence: at, Title: strings.TrimSpace(title)})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"sessionId": forked.ID, "status": "forked", "forkedFrom": a.ID, "title": forked.Title, "cwd": forked.Cwd}, func() {
					fmt.Printf("Forked %s as %s (%s)\n", a.ID, forked.ID, forked.Title)
				})
				return nil
			})
		},
	}
	cmd.Flags().Int64Var(&at, "at", 0, "Last timeline position to copy (default: the whole conversation)")
	cmd.Flags().StringVar(&title, "title", "", "Title of the new session (default: the original's with \"(fork)\")")
	return cmd
}

func newSessionSideChatCmd() *cobra.Command {
	var noWait bool
	var timeoutFlag string
	var attach cmdutil.AttachFlags
	cmd := &cobra.Command{
		Use:   "side-chat <session-id> <question>",
		Short: "Ask a question in a side chat that knows a session's conversation, without interrupting the session",
		Long:  "Ask a question in a side chat that knows a session's conversation, without interrupting the session. The answer is printed. The side chat is a session of its own that kaji send continues, and it is archived or deleted with its session. The exit code is not zero when the turn failed, was stopped or did not finish within --timeout.",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			question := strings.TrimSpace(strings.Join(args[1:], " "))
			if question == "" {
				return errors.New("a question is required")
			}
			timeout, err := cmdutil.ParseDurationFlag("--timeout", timeoutFlag)
			if err != nil {
				return err
			}
			files, err := attach.Read()
			if err != nil {
				return err
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			watch := newSessionWatch()
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout+cmdutil.UploadTimeout(files))
			defer dcancel()
			cl, err := cmdutil.DialClient(dctx, watch.handlers())
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				return err
			}
			attachments, err := cmdutil.Upload(dctx, cl, a.Cwd, files)
			if err != nil {
				return err
			}
			side, err := cl.CreateSideChat(dctx, protocol.SideChatCreateRequest{ParentSessionID: a.ID, Prompt: question, Attachments: attachments})
			if err != nil {
				return err
			}
			if noWait {
				cmdutil.PrintOutput(WaitResult{SessionID: side.ID, Status: "sent"}, func() { fmt.Printf("Asked in side chat %s\n", side.ID) })
				return nil
			}
			out, err := waitForSentMessage(ctx, cl, watch, side.ID, queuedMessageID(side, "", question), timeout, nil)
			if err != nil {
				return err
			}
			return finishWait(describeWait(out, side.ID, timeout))
		},
	}
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Return the side chat's ID immediately without waiting for the answer")
	cmd.Flags().StringVar(&timeoutFlag, "timeout", "10m", "Maximum time to wait (e.g. 30s, 5m)")
	attach.Bind(cmd.Flags())
	return cmd
}
