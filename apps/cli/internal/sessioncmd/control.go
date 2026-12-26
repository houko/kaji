//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewControlCmd is the kaji control group, for whoever manages the work of several hosts.
func NewControlCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "control",
		Short: "Follow the sessions of all connected hosts from one control center",
		Long:  "A control center is a daemon that follows the sessions and the machines of its connected hosts (kaji hub), keeps a register of the tasks given out, and reports to a webhook: what matters at once, and a digest from time to time. Make a daemon one with kaji daemon config set control_center.enabled true and control_center.webhook_url. Hosts need no configuration, and where work runs stays as it is.",
	}
	cmd.AddCommand(newControlStatusCmd(), newControlSessionsCmd(), newControlRegisterCmd(), newControlDigestCmd(), newControlTestCmd(), newControlLinkCmd())
	return cmd
}

// withControlCenter calls fn with a client of a daemon that knows control centers.
func withControlCenter(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(timeout, func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.ControlCenter {
			return fmt.Errorf("the daemon %s is too old for kaji control; update it first", cl.ServerInfo().Version)
		}
		return fn(ctx, cl)
	})
}

// controlStatus is what kaji control status prints with --json.
type controlStatus struct {
	protocol.ControlStatus
	Pages *protocol.ControlPages `json:"pages,omitempty"`
}

func newControlStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the hosts and the registered tasks",
		Long:  "Show the hosts, the sessions that wait for an answer and for how long, and the registered tasks as the control center knows them, and what else goes on at the hosts: agents that cannot be used, new work that waits for a host, swarms, cloud nodes and what they cost today, updates, errors in config.yaml and sign-ins that end. With --json the sessions of every host are listed too. An offline host is shown with its last known state.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return withControlCenter(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.ControlStatus(ctx)
				if err != nil {
					return err
				}
				pages := cmdutil.ControlPages(ctx, cl)
				cmdutil.PrintOutput(controlStatus{st, pages}, func() {
					hosts := make([]protocol.ControlDigestHost, 0, len(st.Hosts))
					var kept [][]string
					for _, h := range st.Hosts {
						sum := protocol.ControlDigestHost{Name: h.Name, Online: h.Online, Version: h.Version, Error: h.Error, Load: h.Load, Placement: h.Placement, GC: h.GC, Details: h.Details, Sessions: map[string]int{}}
						for _, s := range h.Sessions {
							if !protocol.SessionStateFinished(s.State) {
								sum.Sessions[s.State]++
							}
							if s.Kept != nil {
								kept = append(kept, []string{s.ID, cmdutil.OrDash(cmdutil.OneLine(s.Title, 40)), h.Name, s.Kept.Text()})
							}
						}
						hosts = append(hosts, sum)
					}
					printControl(hosts, st.Tasks, st.NeedsInput)
					printHostDetails(hosts)
					if len(kept) > 0 {
						fmt.Println("\nFinished sessions that are kept:")
						cmdutil.PrintTable([]string{"SESSION", "TITLE", "HOST", "KEPT FOR"}, kept)
					}
					printRepositories(st.Repositories, st.GitHubHook)
					printRollout(st.Rollout)
					printDelivery(st.Delivery)
					switch {
					case !st.Webhook:
						fmt.Println("\nNo webhook is set: kaji daemon config set control_center.webhook_url URL")
					case st.NextDigest != nil:
						fmt.Printf("\nNext digest: %s\n", st.NextDigest.Local().Format("2006-01-02 15:04"))
					}
					if pages != nil {
						fmt.Println()
						printPages(*pages)
					}
				})
				return nil
			})
		},
	}
}

func newControlDigestCmd() *cobra.Command {
	var send bool
	cmd := &cobra.Command{
		Use:   "digest",
		Short: "Show the digest as it would be sent now, or send it",
		Long:  "Show the digest of the tasks, hosts, sessions, swarms and cloud nodes as it would be sent to the webhook now. With --send it is sent too; the periodic digest stays on its schedule, which control_center.digest_interval sets, and is left out when it would say nothing new.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return withControlCenter(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				digest, err := cl.ControlDigest(ctx, send)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(digest, func() {
					printControl(digest.Hosts, digest.Tasks, digest.NeedsInput)
					printHostDetails(digest.Hosts)
					fmt.Println()
					printSessionReports(digest.Sessions)
					if n := digest.FinishedEarlier; n > 0 {
						fmt.Printf("%d more finished over a day ago.\n", n)
					}
					printPullRequestEvents(digest.PullRequests)
					printRollout(digest.Rollout)
				})
				if send {
					fmt.Fprintln(os.Stderr, "The digest is on its way to the webhook.")
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&send, "send", false, "Also send the digest to the webhook")
	return cmd
}

func newControlTestCmd() *cobra.Command {
	var event string
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Send a sample event to the webhook and show what the receiver answers",
		Long:  "Send a sample event to the webhook of the control center, signed like every other, and show what the receiver answers. The event has \"test\": true and made-up content. It is sent once, at once and also when control_center.events leaves its type out. The command fails when the receiver does not accept it.",
		Example: "  kaji control test\n" +
			"  kaji control test --event pr.merged",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return withControlCenter(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.TestControlWebhook(ctx, event)
				if protocol.IsUnsupportedRPCError(err) {
					return fmt.Errorf("the daemon %s is too old for kaji control test; update it first", cl.ServerInfo().Version)
				}
				if err != nil {
					return err
				}
				if res.LeftOut {
					fmt.Fprintf(os.Stderr, "control_center.events leaves %s out, so real events of this type are not sent.\n", res.Event.Type)
				}
				if res.Error != "" {
					return fmt.Errorf("the sample %s was not delivered: %s", res.Event.Type, res.Error)
				}
				cmdutil.PrintOutputIDs(res, []string{res.Event.ID}, func() {
					fmt.Printf("The receiver accepted the sample %s with status %d in %d ms (id %s).\n", res.Event.Type, res.Status, res.DurationMillis, res.Event.ID)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&event, "event", "", "Type of the event: "+strings.Join(protocol.ControlTestTypes, ", ")+" (default "+protocol.HookControlTest+")")
	return cmd
}

func newControlRegisterCmd() *cobra.Command {
	var (
		title, eta, session, on                             string
		provider, model, mode, thinking, profile, cwd       string
		isolation, worktreeMode, slug, newBranch, base, ref string
		options, labels                                     []string
		prNumber                                            int
		override                                            bool
		placement                                           placementFlags
	)
	cmd := &cobra.Command{
		Use:   "register KEY [prompt]",
		Short: "Register a task and start a session for it, unless it has one",
		Long:  "Register a task under a key of your choice, such as an issue ID, and start a session for it with the prompt. A key that is registered already starts nothing: the answer is its session, whatever its state, until that session is archived or --override gives the task to a new one. Registering again with --title or --eta updates them. With --session the task goes to a session that exists. The command does not wait for the session to finish.",
		Example: "  kaji control register PROJ-42 \"Fix the login redirect\" --provider claude --eta 2h --new-workspace worktree\n" +
			"  kaji control register PROJ-42 \"Fix the login redirect\" --provider claude --on auto --node-selector os=darwin\n" +
			"  kaji control register PROJ-43 --session se-1a2b3c4d",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.ControlTaskRegisterRequest{Title: strings.TrimSpace(title), Override: override}
			var err error
			if req.Key, err = protocol.NormalizeControlTaskKey(args[0]); err != nil {
				return err
			}
			if req.ETA, err = parseETA(eta); err != nil {
				return err
			}
			prompt := strings.TrimSpace(strings.Join(args[1:], " "))
			switch {
			case session != "" && (prompt != "" || on != ""):
				return errors.New("--session names the session of the task, so it cannot be combined with a prompt or --on")
			case on != "" && on != onAuto:
				return fmt.Errorf("--on takes only %s; to choose the host yourself, start the session there and register it with --session", onAuto)
			case on != "" && profile != "":
				return errors.New("--on auto cannot be combined with --profile, which belongs to one host")
			case on != "" && isolation == "":
				isolation = "worktree"
			}
			rules, err := placement.rules(on == onAuto)
			if err != nil {
				return err
			}
			if err := cmdutil.CheckPRNumber(cmd.Flags(), prNumber); err != nil {
				return err
			}
			timeout := cmdutil.WorktreeTimeout
			if on == onAuto {
				timeout = protocol.PlacedWorktreeTimeout
			}
			return withControlCenter(timeout, func(ctx context.Context, cl *client.Client) error {
				switch {
				case session != "":
					// A session of another host is known by its whole ID only.
					req.SessionID = session
					if s, err := cmdutil.ResolveSession(ctx, cl, session); err == nil {
						req.SessionID = s.ID
					}
				case prompt != "":
					dir, err := cmdutil.WorkingDir(cwd)
					if err != nil {
						return err
					}
					ws, err := cmdutil.WorkspaceRequest("--new-workspace", "--worktree-mode", dir, "", isolation, worktreeMode, slug, newBranch, base, ref, prNumber)
					if err != nil {
						return err
					}
					cfg := protocol.SessionConfig{ProfileID: profile, Mode: mode, ThinkingOption: strings.TrimSpace(thinking), Title: req.Title}
					cfg.Provider, cfg.Model = cmdutil.SplitProviderModel(provider)
					cfg.Model = cmp.Or(model, cfg.Model)
					if profile != "" {
						// As for kaji run, the defaults of these flags stand for a session without a profile.
						if !cmd.Flags().Changed("provider") {
							cfg.Provider = ""
						}
						if !cmd.Flags().Changed("mode") {
							cfg.Mode = ""
						}
					}
					if cfg.Labels, err = parseKeyValues("--label", labels); err != nil {
						return err
					}
					if cfg.ProviderOptions, err = checkRunConfig(ctx, cl, cfg, dir, "", cmd.Flags().Changed("mode"), options); err != nil {
						return err
					}
					if on != "" {
						if ws.Placement, err = placementRequest(cl, cfg.Provider, rules); err != nil {
							return err
						}
					}
					ws.InitialSession, ws.InitialPrompt = &cfg, prompt
					ws.CallerSessionID = cmdutil.ResolveCallerSessionID(ctx, cl)
					req.Workspace = &ws
				}
				res, err := cl.RegisterControlTask(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(res, []string{res.Task.SessionID}, func() { printRegistered(res) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&title, "title", "", "Title of the task and its session")
	f.StringVar(&eta, "eta", "", "When the task should be done: a duration from now such as 2h, or an RFC 3339 time")
	f.StringVar(&session, "session", "", "Give the task to this session of the control center or of a connected host")
	f.BoolVar(&override, "override", false, "Start a new session even if the task has one, which goes on")
	f.StringVar(&on, "on", "", "auto starts the session in a new worktree on the least loaded host")
	placement.bind(f)
	f.StringVar(&provider, "provider", "demo", "Session provider, or provider/model")
	f.StringVar(&model, "model", "", "Model ID")
	f.StringVar(&mode, "mode", "default", "Session mode")
	f.StringVar(&thinking, "thinking", "", "Thinking option")
	f.StringVar(&profile, "profile", "", "Session profile")
	f.StringArrayVar(&options, "option", nil, "Provider option as key=value (repeatable)")
	f.StringArrayVar(&labels, "label", nil, "Session label as key=value (repeatable)")
	f.StringVar(&cwd, "cwd", "", "Directory of the project (default: the current one)")
	f.StringVar(&isolation, "new-workspace", "", "Workspace to create: local or worktree")
	f.StringVar(&worktreeMode, "worktree-mode", "", "How the worktree is made, as for kaji run")
	f.StringVar(&slug, "worktree-slug", "", "Directory name of the worktree")
	f.StringVar(&newBranch, "new-branch", "", "Name of the worktree's new branch")
	f.StringVar(&base, "base", "", "Branch the new branch starts from")
	f.StringVar(&ref, "branch", "", "Existing branch to check out in the worktree")
	f.IntVar(&prNumber, "pr-number", 0, "Pull request to check out in the worktree")
	return cmd
}

// parseETA reads a duration from now or a point in time; empty is no ETA.
func parseETA(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		t = t.UTC()
		return &t, nil
	}
	d, err := cmdutil.ParseDurationFlag("--eta", raw)
	if err != nil {
		return nil, fmt.Errorf("%w; give a duration such as 2h or an RFC 3339 time", err)
	}
	t := time.Now().Add(d).UTC().Truncate(time.Second)
	return &t, nil
}

func printRegistered(res protocol.ControlTaskRegisterResponse) {
	t := res.Task
	where := ""
	if t.HostID != "" {
		where = " on " + t.HostName
	}
	if res.Existing {
		fmt.Printf("Task %s already has session %s%s (%s). Nothing was started; use --override to start another.\n", t.Key, t.SessionID, where, controlState(t))
		return
	}
	fmt.Printf("Task %s has session %s%s (%s).\n", t.Key, t.SessionID, where, controlState(t))
}

// printRollout says where the newest version is live.
func printRollout(r *protocol.HookRollout) {
	if r != nil {
		fmt.Printf("\nKaji: %s\n", r.Summary)
	}
}

func printControl(hosts []protocol.ControlDigestHost, tasks []protocol.ControlTask, waiting []protocol.ControlNeedsInput) {
	rows := make([][]string, 0, len(hosts))
	for _, h := range hosts {
		state, load := "online", "-"
		if !h.Online {
			state = "offline"
		}
		if h.Error != "" {
			state += ": " + cmdutil.OneLine(h.Error, 60)
		}
		room := "-"
		if h.Online {
			load = protocol.PressureNone
			if h.Load != nil {
				load = h.Load.Level
			}
			switch p := h.Placement; {
			case p == nil:
				room = "unknown"
			case p.Reason != "":
				room = "0: " + protocol.PlacementReasonText(p.Reason, p.Load, protocol.HostRules{})
			case p.Load != nil && p.Load.Slots != nil:
				room = fmt.Sprintf("%d (cap %d)", *p.Load.Slots, p.Load.Caps.MaxSessions)
			}
		}
		var counts []string
		for _, s := range slices.Sorted(maps.Keys(h.Sessions)) {
			counts = append(counts, fmt.Sprintf("%d %s", h.Sessions[s], s))
		}
		rows = append(rows, []string{h.Name, state, cmdutil.OrDash(h.Version), cmdutil.OrDash(strings.Join(counts, ", ")), room, load, freedSpace(h.GC)})
	}
	cmdutil.PrintTable([]string{"HOST", "STATUS", "VERSION", "SESSIONS", "CAN START NOW", "PRESSURE", "LAST FREED"}, rows)
	fmt.Println()
	if len(waiting) > 0 {
		rows = rows[:0]
		for _, w := range waiting {
			host := w.HostName
			if w.HostOffline {
				host += " (offline)"
			}
			rows = append(rows, []string{waitedFor(w), cmdutil.OrDash(cmdutil.OneLine(w.Session.Title, 40)), w.Session.ID, host, cmdutil.OrDash(w.TaskKey)})
		}
		cmdutil.PrintTable([]string{"NEEDS INPUT FOR", "TITLE", "SESSION", "HOST", "TASK"}, rows)
		fmt.Println()
	}
	if len(tasks) == 0 {
		fmt.Println("No tasks are registered.")
		return
	}
	rows = rows[:0]
	for _, t := range tasks {
		eta := "-"
		if t.ETA != nil {
			eta = t.ETA.Local().Format("2006-01-02 15:04")
			if t.Overdue {
				eta += " (overdue)"
			}
		}
		rows = append(rows, []string{t.Key, cmdutil.OrDash(cmdutil.OneLine(t.Title, 40)), controlState(t), cmdutil.OrDash(t.SessionID), cmdutil.OrDash(t.HostName), eta})
	}
	cmdutil.PrintTable([]string{"TASK", "TITLE", "STATE", "SESSION", "HOST", "ETA"}, rows)
}

// printHostDetails lists what goes on at the hosts besides their sessions, as far as it is worth a look.
func printHostDetails(hosts []protocol.ControlDigestHost) {
	if rows := hostDetailRows(hosts); len(rows) > 0 {
		fmt.Println("\nAt the hosts:")
		cmdutil.PrintTable([]string{"HOST", "WHAT", "STATE"}, rows)
	}
}

func hostDetailRows(hosts []protocol.ControlDigestHost) (rows [][]string) {
	for _, h := range hosts {
		d := h.Details
		if d == nil {
			continue
		}
		add := func(what, state string) {
			rows = append(rows, []string{h.Name, cmdutil.OneLine(what, 50), cmdutil.OneLine(state, 160)})
		}
		if d.ConfigError != "" {
			add("config.yaml", d.ConfigError)
		}
		for _, p := range d.Providers {
			if !p.Ready {
				add(cmp.Or(p.Name, p.ID), "cannot be used: "+cmp.Or(p.Error, "not ready"))
			}
		}
		for _, a := range d.Auth {
			switch {
			case a.Error != "":
				add(a.Name, a.Error)
			case a.ExpiresAt != nil:
				add(a.Name, "ends "+a.ExpiresAt.Local().Format("2006-01-02 15:04"))
			}
		}
		if u := d.Update; u != nil && slices.Contains([]string{protocol.AutoUpdateInstalling, protocol.AutoUpdateWaiting, protocol.AutoUpdateFailed, protocol.AutoUpdateError}, u.State) {
			add(strings.TrimSpace("Kaji "+u.Latest), "update "+strings.TrimSuffix(u.State+": "+u.Detail, ": "))
		}
		for _, w := range d.Queue {
			add(cmp.Or(w.Title, w.Key, "new work"), "waits for a host: "+strings.Join(w.Reasons, "; "))
		}
		for _, s := range d.Swarms {
			state := fmt.Sprintf("%d queued, %d running, %d done", s.Queued, s.Running, s.Done)
			if s.Waiting != "" {
				state += "; " + s.Waiting
			}
			add("swarm "+s.SwarmID, state)
		}
		for _, n := range d.CloudNodes {
			state := string(n.Phase)
			if why := cmp.Or(n.Error, n.Missing, n.Detail); why != "" {
				state += ": " + why
			}
			add("cloud node "+cmp.Or(n.Spec.Name, n.ID)+" at "+n.Spec.Provider, state)
		}
		for _, b := range d.CloudBudgets {
			if b.Budget != nil {
				add("cloud budget of "+b.Provider, fmt.Sprintf("%.2f of %.2f USD used today", b.Budget.SpentUSD, b.Budget.DailyUSD))
			}
		}
	}
	return rows
}

// waitedFor is how long a session has waited for an answer, in minutes.
func waitedFor(w protocol.ControlNeedsInput) string {
	age := "under 1m"
	if d := (time.Duration(w.AgeSeconds) * time.Second).Truncate(time.Minute); d > 0 {
		age = strings.TrimSuffix(d.String(), "0s")
	}
	if w.Stuck {
		age += " (stuck)"
	}
	return age
}

func controlState(t protocol.ControlTask) string {
	state := cmp.Or(t.State, "unknown")
	switch {
	case t.Pending:
		return "start unfinished"
	case t.HostOffline:
		return state + " (host offline)"
	}
	return state
}

// printRepositories lists the repositories whose pull requests are watched, and whether GitHub's webhooks can arrive.
func printRepositories(repos []protocol.WatchedRepository, hook *protocol.GitHubHookStatus) {
	if hook != nil {
		state := "open"
		if hook.Error != "" {
			state = "not open (" + hook.Error + ")"
		}
		fmt.Printf("\nGitHub webhook: %s%s, %s\n", hook.Listen, protocol.GitHubHookPath, state)
	}
	if len(repos) == 0 {
		return
	}
	rows := make([][]string, 0, len(repos))
	for _, r := range repos {
		read := "-"
		if r.ReadAt != nil {
			read = r.ReadAt.Local().Format("2006-01-02 15:04:05")
		}
		delivered := "-"
		if r.DeliveredAt != nil {
			delivered = r.DeliveredAt.Local().Format("2006-01-02 15:04:05")
		}
		rows = append(rows, []string{r.Repository, read, delivered, cmdutil.OrDash(cmdutil.OneLine(r.Error, 100))})
	}
	fmt.Println()
	cmdutil.PrintTable([]string{"REPOSITORY", "LAST READ", "LAST DELIVERY", "ERROR"}, rows)
}

// printDelivery says how the deliveries to the webhook go.
func printDelivery(d *protocol.WebhookDelivery) {
	if d == nil {
		return
	}
	last := "nothing delivered since the daemon started"
	if d.DeliveredAt != nil {
		last = "last delivery " + d.DeliveredAt.Local().Format("2006-01-02 15:04:05")
	}
	fmt.Printf("\nWebhook: %s, %d waiting\n", last, d.Waiting)
	if d.Error != "" {
		fmt.Printf("The last attempt failed: %s\n", cmdutil.OneLine(d.Error, 200))
	}
}

// printPullRequestEvents lists what happened to pull requests since the last periodic digest.
func printPullRequestEvents(events []protocol.ControlPullRequestEvent) {
	if len(events) == 0 {
		return
	}
	rows := make([][]string, 0, len(events))
	for _, ev := range events {
		pr, session := ev.PullRequest, ""
		if ev.Session != nil {
			session = ev.Session.ID
		}
		what := strings.ReplaceAll(strings.TrimPrefix(ev.Type, "pr."), "_", " ")
		rows = append(rows, []string{ev.Time.Local().Format("2006-01-02 15:04"), what, fmt.Sprintf("%s#%d", pr.ProjectPath, pr.Number), cmdutil.OneLine(pr.Title, 50), cmdutil.OrDash(session), pr.URL})
	}
	fmt.Println()
	cmdutil.PrintTable([]string{"TIME", "PULL REQUEST", "NUMBER", "TITLE", "SESSION", "URL"}, rows)
}

// freedSpace says how much the last garbage collection of a host freed, and when.
func freedSpace(gc *protocol.GCSummary) string {
	if gc == nil {
		return "-"
	}
	return protocol.FormatBytes(uint64(gc.FreedBytes)) + " on " + gc.At.Local().Format("2006-01-02 15:04")
}
