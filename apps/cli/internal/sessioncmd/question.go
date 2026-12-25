//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const planQuestion = "plan"

// NewQuestionCmd answers what a paused session asked: a form of questions or the approval of a plan.
func NewQuestionCmd() *cobra.Command {
	root := &cobra.Command{Use: "question", Short: "Answer questions and plan approvals that paused sessions wait for"}
	cmdutil.AddOnFlag(root)
	ls := &cobra.Command{
		Use:   "ls",
		Short: "List pending questions with their options",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				sessions, err := cl.ListSessions(ctx, "", true)
				if err != nil {
					return err
				}
				pending := []protocol.SessionQuestionRequest{}
				for _, a := range sessions {
					pending = append(pending, a.PendingQuestions...)
				}
				cmdutil.PrintOutput(pending, func() {
					if len(pending) == 0 {
						fmt.Println("No pending questions.")
						return
					}
					for i, q := range pending {
						if i > 0 {
							fmt.Println()
						}
						fmt.Print(questionText(q))
					}
				})
				return nil
			})
		},
	}
	var id, note string
	add := func(use, short, long string, args cobra.PositionalArgs, build func(q protocol.SessionQuestionRequest, args []string) (protocol.QuestionAnswerRequest, error), done string) {
		cmd := &cobra.Command{
			Use: use, Short: short, Long: long, Args: args,
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					a, err := cmdutil.ResolveSession(ctx, cl, args[0])
					if err != nil {
						return err
					}
					q, err := selectQuestion(a, id)
					if err != nil {
						return err
					}
					req, err := build(q, args[1:])
					if err != nil {
						return err
					}
					req.SessionID, req.QuestionID = a.ID, q.ID
					if err := cl.AnswerQuestion(ctx, req); err != nil {
						return err
					}
					cmdutil.PrintOutput(map[string]any{"sessionId": a.ID, "questionId": q.ID, "result": done, "answers": req.Answers}, func() { fmt.Printf("%s  %s\n", q.ID, done) })
					return nil
				})
			},
		}
		cmd.Flags().StringVar(&id, "question", "", "Question ID, when the session has several")
		cmd.Flags().StringVar(&note, "note", "", "Additional text for the session")
		root.AddCommand(cmd)
	}
	root.AddCommand(ls)
	add("answer <session-id> <answer...>", "Answer the questions of a session", "Pass one answer per question, in the order of kaji question ls: the number or label of an option, several separated by commas where more than one is allowed, or your own text.", cobra.MinimumNArgs(2),
		func(q protocol.SessionQuestionRequest, args []string) (protocol.QuestionAnswerRequest, error) {
			answers, err := questionAnswers(q, args)
			if err == nil && note != "" {
				answers[protocol.QuestionNotes] = note
			}
			return protocol.QuestionAnswerRequest{Approved: true, Answers: answers}, err
		}, "answered")
	add("approve <session-id>", "Approve the plan of a session", "", cobra.ExactArgs(1),
		func(q protocol.SessionQuestionRequest, _ []string) (protocol.QuestionAnswerRequest, error) {
			if q.Kind != planQuestion {
				return protocol.QuestionAnswerRequest{}, errors.New("this is a question, not a plan; use kaji question answer" + cmdutil.OnArg())
			}
			return protocol.QuestionAnswerRequest{Approved: true, Feedback: note}, nil
		}, "approved")
	add("decline <session-id>", "Decline a question, or send a plan back with --note", "", cobra.ExactArgs(1),
		func(protocol.SessionQuestionRequest, []string) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{Feedback: note}, nil
		}, "declined")
	return root
}

func selectQuestion(a protocol.SessionSnapshot, id string) (protocol.SessionQuestionRequest, error) {
	pending := a.PendingQuestions
	if id != "" {
		if i := slices.IndexFunc(pending, func(q protocol.SessionQuestionRequest) bool { return q.ID == id }); i >= 0 {
			return pending[i], nil
		}
		return protocol.SessionQuestionRequest{}, fmt.Errorf("question %s is not pending for session %s", id, a.ID)
	}
	switch len(pending) {
	case 0:
		return protocol.SessionQuestionRequest{}, fmt.Errorf("no pending question for session %s", a.ID)
	case 1:
		return pending[0], nil
	}
	return protocol.SessionQuestionRequest{}, fmt.Errorf("session %s has %d pending questions, choose one with --question (see kaji question ls%s)", a.ID, len(pending), cmdutil.OnArg())
}

// questionAnswers maps one argument per question to the answers the daemon expects, keyed by the header of the question, else its text.
func questionAnswers(q protocol.SessionQuestionRequest, args []string) (map[string]string, error) {
	if q.Kind == planQuestion {
		return nil, fmt.Errorf("this is a plan; use kaji question approve%[1]s or kaji question decline%[1]s", cmdutil.OnArg())
	}
	if len(q.Questions) == 1 {
		args = []string{strings.Join(args, " ")}
	}
	if len(args) != len(q.Questions) {
		return nil, fmt.Errorf("the session asked %d questions, pass one quoted answer for each", len(q.Questions))
	}
	out := map[string]string{}
	for i, item := range q.Questions {
		answer, err := questionAnswer(item, strings.TrimSpace(args[i]))
		if err != nil {
			return nil, err
		}
		out[cmp.Or(item.Header, item.Question)] = answer
	}
	return out, nil
}

func questionAnswer(item protocol.SessionQuestionItem, answer string) (string, error) {
	if answer == "" {
		return "", fmt.Errorf("empty answer to %q", item.Question)
	}
	option := func(s string) (string, bool, error) {
		for _, o := range item.Options {
			if strings.EqualFold(o.Label, s) {
				return o.Label, true, nil
			}
		}
		n, err := strconv.Atoi(s)
		if err != nil || len(item.Options) == 0 {
			return s, false, nil
		}
		if n < 1 || n > len(item.Options) {
			return "", false, fmt.Errorf("%q has options 1–%d, not %d", item.Question, len(item.Options), n)
		}
		return item.Options[n-1].Label, true, nil
	}
	label, matched, err := option(answer)
	if err != nil || matched || !item.MultiSelect {
		return label, err
	}
	var picked []string
	for part := range strings.SplitSeq(answer, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		label, _, err := option(part)
		if err != nil {
			return "", err
		}
		if !slices.Contains(picked, label) {
			picked = append(picked, label)
		}
	}
	return strings.Join(picked, ", "), nil
}

func questionText(q protocol.SessionQuestionRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  session %s", q.ID, cmp.Or(q.Kind, "question"), q.SessionID)
	if q.Title != "" {
		fmt.Fprintf(&b, "  %s", q.Title)
	}
	b.WriteByte('\n')
	if q.PlanText != "" {
		fmt.Fprintln(&b, strings.TrimSpace(q.PlanText))
	}
	for i, item := range q.Questions {
		fmt.Fprintf(&b, "%d. %s", i+1, item.Question)
		if item.MultiSelect {
			b.WriteString(" (several allowed)")
		}
		b.WriteByte('\n')
		for j, o := range item.Options {
			fmt.Fprintf(&b, "   %d) %s", j+1, o.Label)
			if o.Description != "" {
				fmt.Fprintf(&b, " – %s", o.Description)
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// blockedOn names what a paused session waits for the user to decide, or "" when nothing is pending.
func blockedOn(a protocol.SessionSnapshot) string {
	switch {
	case len(a.PendingPermissions) > 0:
		return "permission"
	case len(a.PendingQuestions) > 0:
		return "question"
	}
	return ""
}
