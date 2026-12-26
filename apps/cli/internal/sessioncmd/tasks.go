//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/user"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewTasksCmd is the kaji tasks group, which reads the task ledger.
func NewTasksCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tasks",
		Short: "Look up every task given out on any connected host",
		Long:  "Every daemon keeps a record of each task that was given to one of its sessions, and copies the records of its connected hosts (kaji hub). The records stay after a session is archived or deleted, a daemon restarts or a host goes away.",
	}
	cmd.AddCommand(newTasksListCmd(), newTasksShowCmd(), newTasksCheckCmd("accept", protocol.TaskAccepted, "Record that a task passed its acceptance check"), newTasksCheckCmd("reject", protocol.TaskRejected, "Record that a task did not pass its acceptance check"))
	return cmd
}

func withTaskLedger(fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.TaskLedger {
			return fmt.Errorf("the daemon %s is too old for kaji tasks; update it first", cl.ServerInfo().Version)
		}
		return fn(ctx, cl)
	})
}

// taskHostFlag is --host of kaji tasks list. Everywhere else --host is the address of the daemon to ask, so a value that is one goes there.
type taskHostFlag struct {
	cmd   *cobra.Command
	names []string
}

func (f *taskHostFlag) String() string { return strings.Join(f.names, ",") }
func (f *taskHostFlag) Type() string   { return "name" }
func (f *taskHostFlag) Set(v string) error {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return fmt.Errorf("a host name is required")
	case strings.ContainsAny(v, ":{"):
		return f.cmd.Root().PersistentFlags().Set("host", v)
	default:
		f.names = append(f.names, v)
	}
	return nil
}

func newTasksListCmd() *cobra.Command {
	var (
		statuses []string
		hosts    taskHostFlag
		since    string
		limit    int
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the tasks of all hosts, the last changed first",
		Long:    "List the tasks of all hosts, the last changed first. --host takes the name of a host, or as with other commands the address of the daemon to ask, such as 127.0.0.1:6767.",
		Example: "  kaji tasks list --status running,needs-input\n  kaji tasks list --host studio --since 24h --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			req := protocol.TaskListRequest{Hosts: hosts.names, Limit: limit}
			for _, s := range statuses {
				status, err := protocol.ParseTaskStatus(s)
				if err != nil {
					return err
				}
				req.Statuses = append(req.Statuses, status)
			}
			if limit < 0 {
				return fmt.Errorf("--limit must not be negative")
			}
			var err error
			if req.Since, err = parseSince(since); err != nil {
				return err
			}
			return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ListTasks(ctx, req)
				if err != nil {
					return err
				}
				ids := make([]string, 0, len(res.Tasks))
				for _, t := range res.Tasks {
					ids = append(ids, t.ID)
				}
				cmdutil.PrintOutputIDs(res, ids, func() { printTasks(res.Tasks) })
				if n := res.Total - len(res.Tasks); n > 0 {
					fmt.Fprintf(os.Stderr, "%d more tasks match; raise --limit or narrow the filters.\n", n)
				}
				for _, h := range res.Hosts {
					if h.Error != "" || !h.Online {
						fmt.Fprintf(os.Stderr, "Records of %s may be missing or out of date: %s\n", h.Name, cmp.Or(cmdutil.OneLine(h.Error, 200), "it is offline"))
					}
				}
				return nil
			})
		},
	}
	hosts.cmd = cmd
	f := cmd.Flags()
	f.StringSliceVar(&statuses, "status", nil, "Only tasks with this status: "+strings.Join(protocol.TaskStatuses, ", ")+" (repeatable)")
	f.Var(&hosts, "host", "Only tasks of this host (repeatable)")
	f.StringVar(&since, "since", "", "Only tasks that changed since: a duration such as 24h or 7d, a date, or an RFC 3339 time")
	f.IntVar(&limit, "limit", protocol.DefaultTaskListLimit, fmt.Sprintf("How many tasks to list, at most %d", protocol.MaxTaskListLimit))
	return cmd
}

// parseSince reads a duration back from now, a local date or a point in time; empty is no limit.
func parseSince(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t, err = time.ParseInLocation(time.DateOnly, raw, time.Local)
	}
	if err != nil {
		d, derr := cmdutil.ParseDurationFlag("--since", raw)
		if derr != nil {
			return nil, fmt.Errorf("%w; give a duration such as 24h, a date or an RFC 3339 time", derr)
		}
		t = time.Now().Add(-d)
	}
	t = t.UTC()
	return &t, nil
}

func newTasksShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show ID",
		Short: "Show the record of one task with its history",
		Long:  "Show the record of one task with its history. The ID can be shortened as long as one task has it; the key of a registered task and the ID of its session work too.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
				t, err := cl.GetTask(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(t, []string{t.ID}, func() { printTask(t) })
				return nil
			})
		},
	}
}

func newTasksCheckCmd(name, status, short string) *cobra.Command {
	var by, note string
	cmd := &cobra.Command{
		Use:   name + " ID",
		Short: short,
		Long:  short + ". It replaces the outcome of an earlier check; the history keeps both. The host of the task has to be online, unless it is no longer connected at all.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
				if by == "" {
					by = cmdutil.ResolveCallerSessionID(ctx, cl)
				}
				if by == "" {
					u, err := user.Current()
					if err != nil {
						return fmt.Errorf("say who did the check with --by: %w", err)
					}
					by = u.Username
				}
				t, err := cl.AcceptTask(ctx, protocol.TaskAcceptRequest{ID: args[0], Status: status, By: by, Note: note})
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(t, []string{t.ID}, func() { fmt.Printf("Task %s is %s by %s.\n", t.ID, t.Acceptance.Status, t.Acceptance.By) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "Who did the check (default: the calling session, else the user of this computer)")
	cmd.Flags().StringVar(&note, "note", "", "What was checked or found")
	return cmd
}

func printTasks(tasks []protocol.TaskRecord) {
	if len(tasks) == 0 {
		fmt.Println("No task matches.")
		return
	}
	rows := make([][]string, 0, len(tasks))
	for _, t := range tasks {
		pr, checked := "-", "-"
		if p := t.PullRequest(); p != nil {
			pr = strings.TrimSpace(fmt.Sprintf("#%d %s", p.Number, p.State))
		}
		if t.Acceptance != nil {
			checked = t.Acceptance.Status
		}
		rows = append(rows, []string{t.ID, cmdutil.OrDash(cmdutil.OneLine(cmp.Or(t.Title, t.Prompt), 40)), taskState(t), taskHost(t), cmdutil.OrDash(cmdutil.OneLine(t.Branch, 40)), pr, checked, taskTime(t.UpdatedAt)})
	}
	cmdutil.PrintTable([]string{"TASK", "TITLE", "STATUS", "HOST", "BRANCH", "PR", "ACCEPTANCE", "UPDATED"}, rows)
}

// taskState is the status with what matters most about it.
func taskState(t protocol.TaskRecord) string {
	detail := ""
	switch t.Status {
	case protocol.TaskNeedsInput:
		if len(t.Needs) > 0 {
			detail = taskAge(t.Needs[0].AgeSeconds)
		}
	case protocol.TaskRunning:
		if detail = t.Phase; t.Progress != nil && t.Progress.Total > 0 {
			detail = strings.TrimSpace(fmt.Sprintf("%s %d/%d", detail, t.Progress.Done, t.Progress.Total))
		}
	case protocol.TaskArchived:
		detail = t.Outcome
	}
	if detail == "" {
		return t.Status
	}
	return t.Status + " (" + cmdutil.OneLine(detail, 40) + ")"
}

func taskHost(t protocol.TaskRecord) string {
	host := cmdutil.OrDash(t.HostName)
	if t.HostOffline {
		host += " (offline)"
	}
	return host
}

func taskTime(at time.Time) string { return at.Local().Format("2006-01-02 15:04") }

// taskAge is a wait in minutes.
func taskAge(seconds int64) string {
	return waitedFor(protocol.ControlNeedsInput{AgeSeconds: seconds})
}

func printTask(t protocol.TaskRecord) {
	line := func(name, value string) {
		if strings.TrimSpace(value) != "" {
			fmt.Printf("%-14s %s\n", name+":", value)
		}
	}
	line("Task", t.ID)
	line("Key", t.Key)
	line("Title", t.Title)
	line("Prompt", t.Prompt)
	line("Status", taskState(t))
	line("Failure", t.Failure)
	if p := t.Progress; p != nil {
		done := fmt.Sprint(p.Done)
		if p.Total > 0 {
			done += fmt.Sprintf("/%d", p.Total)
		}
		line("Progress", strings.TrimSpace(done+" "+p.Step))
	}
	line("Checkpoint", t.Checkpoint)
	for _, n := range t.Needs {
		line("Needs", fmt.Sprintf("%s for %s: %s", n.Kind, taskAge(n.AgeSeconds), n.Text))
	}
	line("Dispatched by", t.DispatchedBy.String())
	line("Host", taskHost(t))
	line("Model", strings.Trim(t.Provider+"/"+t.Model, "/"))
	line("Session", t.SessionID)
	line("Branch", t.Branch)
	line("Worktree", t.Worktree)
	for _, p := range t.PullRequests {
		line("Pull request", strings.TrimSpace(fmt.Sprintf("#%d %s %s", p.Number, p.State, p.Title)))
		line("", p.URL)
		line("Merge commit", p.MergeCommit)
		if p.Rollout != nil {
			line("Rolled out", p.Rollout.Version+", seen "+taskTime(p.Rollout.SeenAt))
		}
	}
	accepted := "not checked"
	if a := t.Acceptance; a != nil {
		accepted = fmt.Sprintf("%s by %s, %s", a.Status, a.By, taskTime(a.At))
		if a.Note != "" {
			accepted += ": " + a.Note
		}
	}
	line("Acceptance", accepted)
	line("Created", taskTime(t.CreatedAt))
	line("Updated", taskTime(t.UpdatedAt))
	if t.FinishedAt != nil {
		line("Finished", taskTime(*t.FinishedAt))
	}
	if len(t.History) == 0 {
		return
	}
	fmt.Println()
	rows := make([][]string, 0, len(t.History))
	for _, ev := range t.History {
		rows = append(rows, []string{ev.At.Local().Format("2006-01-02 15:04:05"), ev.Type, cmdutil.OrDash(ev.Status), cmdutil.OrDash(cmdutil.OneLine(ev.Detail, 100))})
	}
	cmdutil.PrintTable([]string{"TIME", "EVENT", "STATUS", "DETAIL"}, rows)
}
