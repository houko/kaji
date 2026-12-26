//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/structured"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- run ---

type RunResult struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	Provider  string `json:"provider"`
	Cwd       string `json:"cwd"`
	Title     string `json:"title"`
	// Host is the connected host the run went to, for --on of later commands; empty for the daemon itself.
	Host string `json:"host,omitempty"`
	// Error says why the run did not finish.
	Error string `json:"error,omitempty"`
}

func toRunResult(a protocol.SessionSnapshot, status string) RunResult {
	if status == "" {
		status = "created"
		if a.Status == protocol.SessionStatusRunning {
			status = "running"
		}
	}
	return RunResult{SessionID: a.ID, Status: status, Provider: a.Provider, Cwd: a.Cwd, Title: a.Title, Host: cmdutil.FlagOn}
}

func printRunResult(r RunResult) {
	cmdutil.PrintOutput(r, func() {
		cmdutil.PrintTable([]string{"SESSION ID", "STATUS", "PROVIDER", "CWD", "TITLE"}, [][]string{{r.SessionID, r.Status, r.Provider, r.Cwd, cmdutil.OrDash(r.Title)}})
	})
}

// onAuto is the --on of a run whose host the daemon chooses.
const onAuto = "auto"

type runOptions struct {
	provider, model, mode, thinking, title, cwd string
	profile                                     string
	noWait, legacyWait, noRules                 bool
	workspace, newWorkspace, legacyWorktree     string
	worktreeMode, worktreeSlug, newBranch       string
	base, branch                                string
	prNumber                                    int
	env, labels, options                        []string
	attach                                      cmdutil.AttachFlags
	waitTimeout, outputSchema                   string
	idempotencyKey                              string
	placement                                   placementFlags
}

func NewRunCmd() *cobra.Command {
	var o runOptions
	cmd := &cobra.Command{
		Use:   "run [prompt]",
		Short: "Create a session with a task and wait for it to finish",
		Long:  "Create a session with a task and wait for it to finish. The exit code is not zero when the turn failed, was stopped or did not finish within --wait-timeout. A session that asks for permission or an answer ends the wait with exit code 0 and the status permission or question. With --on auto the daemon starts the session in a new worktree on the least loaded host that has room for it, see kaji cluster load. A host without the project clones it first. --node-selector and --toleration narrow down or widen the hosts it chooses from by their labels and taints. The prompt may be left out when --image or --file gives the session something to look at.",
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt := strings.TrimSpace(strings.Join(args, " "))
			files, err := o.attach.Read()
			if err != nil {
				return err
			}
			if prompt == "" && (len(args) > 0 || len(files) == 0) {
				return errors.New("a prompt is required")
			}
			// The hidden legacy --wait flag still works: --wait=false behaves like --no-wait.
			wait := !o.noWait && o.legacyWait
			var schema *structured.Schema
			if o.outputSchema != "" {
				s, err := structured.LoadSchema(o.outputSchema)
				if err != nil {
					return err
				}
				if !wait {
					return errors.New("--output-schema cannot be used with --no-wait")
				}
				schema = s
			}
			waitTimeout, err := cmdutil.ParseDurationFlag("--wait-timeout", o.waitTimeout)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("thinking") && strings.TrimSpace(o.thinking) == "" {
				return errors.New("--thinking cannot be empty")
			}
			if err := cmdutil.CheckPRNumber(cmd.Flags(), o.prNumber); err != nil {
				return err
			}
			isolation := o.newWorkspace
			newBranch := o.newBranch
			if o.legacyWorktree != "" {
				if o.newWorkspace != "" {
					return errors.New("--new-workspace and --worktree cannot be combined")
				}
				isolation = "worktree"
				if newBranch == "" && o.branch == "" && o.prNumber == 0 {
					newBranch = o.legacyWorktree
				}
			}
			placed := cmdutil.FlagOn == onAuto
			rules, err := o.placement.rules(placed)
			if err != nil {
				return err
			}
			if placed {
				if o.workspace != "" || o.profile != "" {
					return errors.New("--on auto cannot be combined with --workspace or --profile, which belong to one host")
				}
				if isolation == "" {
					isolation = "worktree"
				}
				// The directory is this daemon's until it has chosen a host.
				cmdutil.FlagOn = ""
			}
			if o.workspace != "" && isolation != "" {
				return errors.New("--workspace cannot be combined with --new-workspace or --worktree")
			}
			cwd := ""
			if o.cwd != "" || o.workspace == "" {
				if cwd, err = cmdutil.WorkingDir(o.cwd); err != nil {
					return err
				}
			}
			wsReq, err := cmdutil.WorkspaceRequest("--new-workspace", "--worktree-mode", cwd, "", isolation, o.worktreeMode, o.worktreeSlug, newBranch, o.base, o.branch, o.prNumber)
			if err != nil {
				return err
			}
			// Without a key of the user's, one is made up, so that a request can be sent again when the daemon is replaced before it answers.
			key := cmp.Or(strings.TrimSpace(o.idempotencyKey), "run-"+uuid.NewString())
			wsReq.IdempotencyKey = key
			wsReq.Subscribe = o.idempotencyKey != "" || placed
			provider, model := cmdutil.SplitProviderModel(o.provider)
			if o.model != "" {
				model = o.model
			}
			mode := o.mode
			if o.profile != "" {
				// The default provider and mode stand for a run without a profile; with one the profile supplies them.
				if !cmd.Flags().Changed("provider") {
					provider = ""
				}
				if !cmd.Flags().Changed("mode") {
					mode = ""
				}
			}
			labels, err := parseKeyValues("--label", o.labels)
			if err != nil {
				return err
			}
			env, err := parseEnvFlags(o.env)
			if err != nil {
				return err
			}

			ctx, stop := cmdutil.SignalContext()
			defer stop()
			cl := &runConn{key: key, more: func(h *client.EventHandlers) {
				h.OnCreationUpdate = func(snap protocol.CreationSnapshot) {
					if o.idempotencyKey != "" && cmdutil.OutputFormat() == cmdutil.FormatTable && !cmdutil.FlagQuiet {
						printCreationProgress(snap)
					}
				}
				h.OnPlacementUpdate = func(up protocol.PlacementUpdate) {
					if !cmdutil.FlagQuiet {
						fmt.Fprintln(os.Stderr, up.Message)
					}
				}
			}}
			if err := cl.dial(ctx); err != nil {
				return err
			}
			defer func() { cl.close() }()

			timeout := cmdutil.WorktreeTimeout
			if placed {
				timeout = protocol.PlacedWorktreeTimeout
			}
			rctx, rcancel := context.WithTimeout(ctx, timeout)
			defer rcancel()
			var ws protocol.Workspace
			// From inside a session (or a workspace terminal), run creates a subagent in the same workspace unless a workspace is named or a new one is requested.
			var target runTarget
			targeted := false
			if o.workspace == "" && isolation == "" {
				target, targeted = resolveRunTarget(rctx, cl.Client)
			}
			if target.callerSessionID != "" && !cmd.Flags().Changed("provider") {
				// The daemon gives a subagent its caller's provider and model.
				provider = ""
			}
			cfg := protocol.SessionConfig{
				ProfileID:      o.profile,
				Provider:       provider,
				Model:          model,
				Mode:           mode,
				ThinkingOption: strings.TrimSpace(o.thinking),
				Title:          o.title,
				Labels:         labels,
				Env:            env,
				NoRules:        o.noRules,
			}
			dir, where := cwd, target
			if o.workspace != "" {
				where.workspaceID = o.workspace
			}
			if o.cwd == "" && where != (runTarget{}) {
				if dir, err = where.dir(rctx, cl.Client); err != nil {
					return err
				}
			}
			// Checked before the workspace is created, so that a refused run leaves none behind.
			if cfg.ProviderOptions, err = checkRunConfig(rctx, cl.Client, cfg, dir, target.callerSessionID, cmd.Flags().Changed("mode"), o.options); err != nil {
				return err
			}
			if workspaceID := o.workspace; workspaceID != "" {
				if ws, err = cmdutil.FindWorkspace(rctx, cl.Client, workspaceID); err != nil {
					return err
				}
				if cwd != "" {
					ws.Cwd = cwd
				}
				fmt.Fprintf(os.Stderr, "Using workspace %s\n", ws.ID)
			} else if targeted {
				// An explicit --cwd wins; otherwise the daemon uses the caller's or the workspace's directory.
				ws.ID = target.workspaceID
				if o.cwd != "" {
					ws.Cwd = cwd
				}
			} else {
				if placed {
					if wsReq.Placement, err = placementRequest(cl.Client, provider, rules); err != nil {
						return err
					}
				}
				var resp protocol.CreateWorkspaceResponse
				if err := cl.resend(rctx, func() (err error) {
					resp, err = cl.CreateWorkspace(rctx, wsReq)
					return err
				}); err != nil {
					return err
				}
				ws = resp.Workspace
				where := ""
				if resp.Host != nil {
					// The rest of the run, and the commands it suggests, go to that host.
					cmdutil.FlagOn, where = resp.Host.ID, " on "+resp.Host.Name
					if err := cl.dial(rctx); err != nil {
						if err = cl.redial(rctx); err != nil {
							return fmt.Errorf("workspace %s was created%s, which cannot be reached now: %w", ws.ID, where, err)
						}
					}
				}
				label := ws.Title
				if ws.Branch != "" && ws.Branch != ws.Title {
					label += " (" + ws.Branch + ")"
				}
				fmt.Fprintf(os.Stderr, "Created workspace %s - %s%s\n", ws.ID, label, where)
				if resp.PlacedBecause != "" {
					fmt.Fprintln(os.Stderr, "Placed there because:", resp.PlacedBecause)
				}
				cmdutil.NoteOtherBranch(wsReq, ws)
				cmdutil.WarnUntrusted(ws)
			}

			var attachments []protocol.SessionAttachment
			if len(files) > 0 {
				dir := ws.Cwd
				if dir == "" {
					if dir, err = target.dir(rctx, cl.Client); err != nil {
						return err
					}
				}
				if attachments, err = cmdutil.Upload(rctx, cl.Client, dir, files); err != nil {
					return err
				}
			}
			createSession := func(p string) (protocol.SessionSnapshot, error) {
				req := protocol.CreateSessionRequest{
					WorkspaceID:     ws.ID,
					Cwd:             ws.Cwd,
					Config:          cfg,
					Prompt:          p,
					Attachments:     attachments,
					CallerSessionID: target.callerSessionID,
					NotifyOnFinish:  target.callerSessionID != "" && !wait,
					IdempotencyKey:  key,
				}
				var ag protocol.SessionSnapshot
				create := func() (err error) {
					ag, err = cl.CreateSession(rctx, req)
					return err
				}
				if p != "" {
					err := cl.resend(rctx, create)
					return ag, err
				}
				// The daemon drops the attachments of a creation without a prompt, so they follow as the session's first message, which the key keeps from being sent twice.
				req.Attachments = nil
				if err := cl.resend(rctx, create); err != nil {
					return ag, err
				}
				sessionID := ag.ID
				err := cl.resend(rctx, func() (err error) {
					ag, err = cl.SendMessage(rctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Attachments: attachments, ClientMessageID: key})
					return err
				})
				return ag, err
			}

			if schema != nil {
				var sessionSnap protocol.SessionSnapshot
				caller := func(cctx context.Context, p string) (string, error) {
					var queuedID string
					var err error
					if sessionSnap.ID == "" {
						if sessionSnap, err = createSession(p); err != nil {
							return "", err
						}
						queuedID = queuedMessageID(sessionSnap, "", p)
					} else if _, queuedID, err = sendMessage(cctx, cl.Client, protocol.SendSessionMessageRequest{SessionID: sessionSnap.ID, Text: p}); err != nil {
						return "", err
					}
					out, err := waitForSentMessage(cctx, cl.Client, cl.watch, sessionSnap.ID, queuedID, waitTimeout, nil)
					if err != nil {
						return "", err
					}
					if out.Status != "completed" {
						return "", fmt.Errorf("no structured output from session %s: %s", sessionSnap.ID, describeWait(out, sessionSnap.ID, waitTimeout).Message)
					}
					msg := strings.TrimSpace(out.LastMessage)
					if msg == "" {
						return "", fmt.Errorf("session %s finished without a structured output message", sessionSnap.ID)
					}
					return msg, nil
				}
				value, err := structured.Generate(ctx, caller, prompt, schema, structured.DefaultMaxRetries)
				if err != nil {
					var rerr *structured.ResponseError
					if errors.As(err, &rerr) {
						details := strings.Join(rerr.ValidationErrors, "\n")
						if details == "" {
							details = rerr.LastResponse
						}
						return fmt.Errorf("%w:\n%s", err, details)
					}
					return err
				}
				return printStructuredValue(value)
			}

			ag, err := createSession(prompt)
			if err != nil {
				return err
			}
			if !wait {
				printRunResult(toRunResult(ag, ""))
				return nil
			}
			stream := cmdutil.OutputFormat() == cmdutil.FormatTable && !cmdutil.FlagQuiet
			var tw *timelineWriter
			if stream {
				tw = newTimelineWriter(os.Stderr, "text", false, true)
			}
			out, err := waitForSentMessage(ctx, cl.Client, cl.watch, ag.ID, queuedMessageID(ag, "", prompt), waitTimeout, func(ev protocol.SessionStreamEvent) {
				if tw != nil {
					tw.handle(ev)
				}
			})
			if tw != nil {
				tw.closeChain()
			}
			if err != nil {
				return err
			}
			result := toRunResult(out.Session, out.Status)
			failure := describeWait(out, ag.ID, waitTimeout).failure()
			if failure != nil {
				result.Error = failure.Error()
			}
			printRunResult(result)
			return failure
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.profile, "profile", "", "Session profile to start from, by name or ID (see kaji profile ls); other flags override it")
	f.StringVar(&o.provider, "provider", "demo", "Provider or provider/model (e.g. claude/opus, codex, demo); inside a session the default is that session's own")
	f.StringVar(&o.model, "model", "", "Model ID")
	f.StringVar(&o.mode, "mode", "default", "Execution mode (default, plan, full-access)")
	f.StringVar(&o.thinking, "thinking", "", "Thinking option ID for this run")
	f.StringArrayVar(&o.options, "option", nil, "Provider option key=value, on or off for a toggle (repeatable; see kaji provider models --options)")
	f.StringVar(&o.title, "title", "", "Session title")
	f.BoolVar(&o.noRules, "no-rules", false, "Do not give it your rules (see kaji rule), as for a review that is to judge on its own")
	f.StringVar(&o.cwd, "cwd", "", "Working directory (default: current, or that of the workspace or session the run belongs to)")
	f.BoolVar(&o.noWait, "no-wait", false, "Return immediately without waiting for completion")
	f.BoolVar(&o.legacyWait, "wait", true, "Wait for completion (default)")
	_ = f.MarkHidden("wait")
	f.StringVar(&o.workspace, "workspace", "", "Run in an existing workspace")
	f.StringVar(&o.newWorkspace, "new-workspace", "", "Create a separate local or worktree workspace")
	f.StringVar(&o.legacyWorktree, "worktree", "", "Create a git worktree on this branch (alias for --new-workspace worktree --new-branch)")
	f.StringVar(&o.worktreeMode, "worktree-mode", "", "Worktree mode: branch-off, checkout-branch or checkout-pr")
	f.StringVar(&o.worktreeSlug, "worktree-slug", "", "Managed worktree directory slug")
	f.StringVar(&o.newBranch, "new-branch", "", "New branch name (branch-off), or a name for the checked-out branch (checkout-pr)")
	f.StringVar(&o.base, "base", "", "Base ref (branch-off)")
	f.StringVar(&o.branch, "branch", "", "Existing branch (checkout-branch)")
	f.IntVar(&o.prNumber, "pr-number", 0, "Pull request number (checkout-pr)")
	o.attach.Bind(f)
	f.StringArrayVar(&o.env, "env", nil, "Environment variable KEY=VALUE for the session process (repeatable)")
	f.StringArrayVar(&o.labels, "label", nil, "Label key=value (repeatable)")
	o.placement.bind(f)
	f.StringVar(&o.waitTimeout, "wait-timeout", "", "Maximum time to wait (e.g. 30s, 5m, 1h). Default: no limit")
	f.StringVar(&o.outputSchema, "output-schema", "", "Print only JSON matching this schema file path or inline JSON schema")
	f.StringVar(&o.idempotencyKey, "idempotency-key", "", "Make the run safe to retry: rerunning with the same key returns the first result instead of creating again")
	return cmd
}

func printStructuredValue(v any) error {
	if cmdutil.OutputFormat() == cmdutil.FormatYAML {
		b, err := cmdutil.ToYAML(v)
		if err != nil {
			return err
		}
		fmt.Print(string(b))
		return nil
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// --- ls ---

type sessionListOptions struct {
	all, global bool
	labels      []string
	thinking    string
	status      string
	cwd         string
}

// filterSessions applies Paseo's `ls` scoping: without -g/-a only sessions in active (non-archived) workspaces, without -a no archived sessions, then label/thinking/status/cwd filters, sorted by state as in sessionStates and newest first.
func filterSessions(list []protocol.SessionSnapshot, activeWorkspaces map[string]bool, o sessionListOptions, labelFilter map[string]string) []protocol.SessionSnapshot {
	var out []protocol.SessionSnapshot
	for _, a := range list {
		if !o.all && a.Archived {
			continue
		}
		if !o.global && !o.all && activeWorkspaces != nil && !activeWorkspaces[a.WorkspaceID] {
			continue
		}
		if o.thinking != "" && a.ThinkingOption != o.thinking {
			continue
		}
		if o.status != "" && sessionState(a) != o.status {
			continue
		}
		if o.cwd != "" && !isSameOrDescendant(o.cwd, a.Cwd) {
			continue
		}
		match := true
		for k, v := range labelFilter {
			if a.Labels[k] != v {
				match = false
				break
			}
		}
		if match {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.SessionSnapshot) int {
		return cmp.Or(cmp.Compare(slices.Index(sessionStates, sessionState(a)), slices.Index(sessionStates, sessionState(b))), b.CreatedAt.Compare(a.CreatedAt))
	})
	return out
}

func isSameOrDescendant(root, path string) bool {
	if filepath.Separator == '/' && cmdutil.IsWindowsPath(root) {
		root, path = strings.ReplaceAll(root, `\`, "/"), strings.ReplaceAll(path, `\`, "/")
	}
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	if root == path {
		return true
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// listSessions returns the sessions the options ask for, each with its Activity filled in as protocol.SessionActivity reads it, so structured output says it for every session.
func listSessions(ctx context.Context, cl *client.Client, o sessionListOptions, labelFilter map[string]string) ([]protocol.SessionSnapshot, error) {
	list, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		return nil, err
	}
	var active map[string]bool
	if !o.global && !o.all {
		wss, err := cl.ListWorkspaces(ctx, false)
		if err != nil {
			return nil, err
		}
		active = make(map[string]bool, len(wss))
		for _, w := range wss {
			if !w.Archived {
				active[w.ID] = true
			}
		}
	}
	sessions := filterSessions(list, active, o, labelFilter)
	for i := range sessions {
		sessions[i].Activity = protocol.SessionActivity(sessions[i])
	}
	return sessions, nil
}

// listedSession is a session as kaji ls prints it with --json.
type listedSession struct {
	protocol.SessionSnapshot
	State string `json:"state"`
}

func printSessionList(sessions []protocol.SessionSnapshot, all bool) {
	listed := make([]listedSession, 0, len(sessions))
	for _, a := range sessions {
		listed = append(listed, listedSession{a, sessionState(a)})
	}
	cmdutil.PrintOutput(listed, func() {
		if len(sessions) == 0 {
			fmt.Println("No sessions found.")
			return
		}
		rows := make([][]string, 0, len(sessions))
		for _, a := range sessions {
			row := []string{a.ID, stateLabel(a), cmdutil.OrDash(activityLabels[a.Activity]), a.Provider, cmdutil.OrDash(a.Model), cmdutil.OrDash(a.Title), cmdutil.OrDash(cmdutil.FirstNonEmpty(turnElapsed(a), waitingLabel(a.WaitingOn)))}
			if all {
				row = append(row, strconv.FormatBool(a.Archived))
			}
			row = append(row, cmdutil.OrDash(failureReason(a)))
			rows = append(rows, row)
		}
		headers := []string{"SESSION ID", "STATUS", "ACTIVITY", "PROVIDER", "MODEL", "TITLE", "TURN"}
		if all {
			headers = append(headers, "ARCHIVED")
		}
		headers = append(headers, "ERROR")
		cmdutil.PrintTable(headers, rows)
	})
}

func NewListSessionsCmd(name string) *cobra.Command {
	var o sessionListOptions
	var watch bool
	cmd := &cobra.Command{
		Use:   name,
		Short: "List sessions (excludes archived sessions and sessions in archived workspaces by default)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("thinking") && strings.TrimSpace(o.thinking) == "" {
				return errors.New("--thinking cannot be empty")
			}
			labelFilter, err := parseKeyValues("--label", o.labels)
			if err != nil {
				return err
			}
			if o.status != "" && !slices.Contains(sessionStates, o.status) {
				return fmt.Errorf("--status must be one of %s", strings.Join(sessionStates, ", "))
			}
			if o.cwd != "" {
				if o.cwd, err = cmdutil.WorkingDir(o.cwd); err != nil {
					return err
				}
			}
			load := func(ctx context.Context, cl *client.Client) ([]protocol.SessionSnapshot, error) {
				return listSessions(ctx, cl, o, labelFilter)
			}
			show := func(sessions []protocol.SessionSnapshot) { printSessionList(sessions, o.all) }
			if watch {
				ctx, stop := cmdutil.SignalContext()
				defer stop()
				return watchSessionList(ctx, load, show)
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			sessions, err := load(ctx, cl)
			if err != nil {
				return err
			}
			show(sessions)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&watch, "watch", "w", false, "Keep the list up to date until interrupted")
	cmd.Flags().BoolVarP(&o.all, "all", "a", false, "Include archived sessions and sessions in archived workspaces")
	cmd.Flags().BoolVarP(&o.global, "global", "g", false, "Include sessions outside active workspaces")
	cmd.Flags().StringArrayVar(&o.labels, "label", nil, "Filter by label key=value (repeatable)")
	cmd.Flags().StringVar(&o.thinking, "thinking", "", "Filter by thinking option ID")
	cmd.Flags().StringVar(&o.status, "status", "", "Filter by status: "+strings.Join(sessionStates, ", "))
	cmd.Flags().StringVar(&o.cwd, "cwd", "", "Only sessions in this directory or below")
	return cmd
}

// --- send / wait ---

type WaitResult struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

// failure is the error a command ends with when the wait did not end with the session's answer; a session that asks for something has not failed.
func (r WaitResult) failure() error {
	switch r.Status {
	case "done", "permission", "question":
		return nil
	case "error":
		return fmt.Errorf("the session's turn failed: %s", r.Message)
	}
	return errors.New(r.Message)
}

func describeWait(out waitOutcome, sessionID string, timeout time.Duration) WaitResult {
	r := WaitResult{SessionID: sessionID, Status: out.Status}
	// The commands below have to reach the session where this one did.
	sessionID += cmdutil.OnArg()
	switch out.Status {
	case "completed":
		r.Status = "done"
		r.Message = out.LastMessage
	case "timeout":
		if on := waitingLabel(out.Session.WaitingOn); on != "" {
			r.Message = fmt.Sprintf("Session still waits for %s. Run `kaji wait %s` again to keep waiting.", on, sessionID)
		} else if timeout > 0 {
			r.Message = fmt.Sprintf("Session did not finish within %s. Run `kaji wait %s` again to keep waiting.", timeout, sessionID)
		} else {
			r.Message = fmt.Sprintf("Session wait timed out. Run `kaji wait %s` again to keep waiting.", sessionID)
		}
	case "permission":
		r.Message = "Session is waiting for permission"
		if len(out.Session.PendingPermissions) > 0 {
			p := out.Session.PendingPermissions[0]
			r.Message = fmt.Sprintf("Session is waiting for permission: %s (%s). Use `kaji permit allow %s %s`.", p.ToolName, p.ID, sessionID, p.ID)
		}
	case "question":
		r.Message = fmt.Sprintf("Session asked a question. See `kaji question ls%s`, then use `kaji question answer %s <answer>`.", cmdutil.OnArg(), sessionID)
		if q := out.Session.PendingQuestions; len(q) > 0 && q[0].Kind == planQuestion {
			r.Message = fmt.Sprintf("Session is waiting for approval of its plan. See `kaji question ls%s`, then use `kaji question approve %s`.", cmdutil.OnArg(), sessionID)
		}
	case "error":
		r.Message = cmdutil.OrDash(out.Session.LastError)
	case "canceled":
		r.Message = "The session was stopped before it finished."
	case "queued":
		r.Message = fmt.Sprintf("The session has not run the message, which is still in its queue. Run it with `kaji session queue send-now %s %s`.", sessionID, out.QueuedID)
		if out.Session.Status == protocol.SessionStatusError && out.Session.LastError != "" {
			r.Message = fmt.Sprintf("The session's turn before the message failed (%s), and the message is still in its queue. Run it with `kaji session queue send-now %s %s`.", cmdutil.OneLine(out.Session.LastError, 200), sessionID, out.QueuedID)
		}
	case "withdrawn":
		r.Message = "The message was withdrawn from the session's queue, so the session did not run it."
	}
	return r
}

// finishWait prints how a wait ended and returns the error the command ends with. A failure is printed for scripts only, since a person reads it from the error.
func finishWait(r WaitResult) error {
	failure := r.failure()
	if failure != nil && !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
		return failure
	}
	cmdutil.PrintOutput(r, func() {
		if r.Status == "done" {
			fmt.Println(r.Message)
			return
		}
		fmt.Printf("[%s] %s\n", r.Status, r.Message)
	})
	return failure
}

// readPromptInput reads the message from the one place that gives it. With attachments there may be none.
func readPromptInput(args []string, promptFlag, promptFile string, attached bool) (string, error) {
	sources := 0
	var text string
	if len(args) > 0 {
		sources++
		text = strings.Join(args, " ")
	}
	if promptFlag != "" {
		sources++
		text = promptFlag
	}
	if promptFile != "" {
		sources++
		b, err := os.ReadFile(promptFile)
		if err != nil {
			return "", fmt.Errorf("read --prompt-file: %w", err)
		}
		text = string(b)
	}
	if sources == 0 && attached {
		return "", nil
	}
	if sources != 1 {
		return "", errors.New("provide exactly one of a prompt argument, --prompt or --prompt-file")
	}
	if strings.TrimSpace(text) == "" {
		return "", errors.New("the message is empty")
	}
	return text, nil
}

func NewSendCmd() *cobra.Command {
	var promptFlag, promptFile, timeoutFlag, messageID, behavior string
	var attach cmdutil.AttachFlags
	var noWait, notify bool
	cmd := &cobra.Command{
		Use:   "send <session-id> [message]",
		Short: "Send a follow-up prompt to a session and wait for it to finish",
		Long:  "Send a follow-up prompt to a session, wait for it to finish and print the answer. The exit code is not zero when the turn failed, was stopped or did not finish within --timeout, and when the message was withdrawn from the session's queue. The message may be left out when --image or --file gives the session something to look at.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := attach.Read()
			if err != nil {
				return err
			}
			text, err := readPromptInput(args[1:], promptFlag, promptFile, len(files) > 0)
			if err != nil {
				return err
			}
			timeout, err := cmdutil.ParseDurationFlag("--timeout", timeoutFlag)
			if err != nil {
				return err
			}
			if notify && cmdutil.FlagOn != "" {
				return errors.New("--notify cannot be used with --on: the connected host does not know the session running this command")
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			watch := newSessionWatch()
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout+cmdutil.UploadTimeout(files))
			cl, err := cmdutil.DialClient(dctx, watch.handlers())
			if err != nil {
				dcancel()
				return err
			}
			defer cl.Close()
			ag, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				dcancel()
				return err
			}
			attachments, err := cmdutil.Upload(dctx, cl, ag.Cwd, files)
			if err != nil {
				dcancel()
				return err
			}
			caller := cmdutil.ResolveCallerSessionID(dctx, cl)
			if noWait && !cmd.Flags().Changed("notify") {
				notify = ag.ParentSessionID == caller
			}
			sent, queuedID, err := sendMessage(dctx, cl, protocol.SendSessionMessageRequest{
				SessionID:          ag.ID,
				Text:               text,
				Attachments:        attachments,
				ClientMessageID:    messageID,
				SourceSessionID:    caller,
				ActiveTurnBehavior: behavior,
				NotifyOnFinish:     notify && caller != "",
			})
			dcancel()
			if err != nil {
				return err
			}
			if noWait {
				status := "sent"
				if queuedID != "" {
					status = "queued"
				}
				r := WaitResult{SessionID: sent.ID, Status: status}
				cmdutil.PrintOutput(r, func() { fmt.Printf("Sent to %s (%s)\n", sent.ID, status) })
				return nil
			}
			out, err := waitForSentMessage(ctx, cl, watch, ag.ID, queuedID, timeout, nil)
			if err != nil {
				return err
			}
			return finishWait(describeWait(out, ag.ID, timeout))
		},
	}
	cmd.Flags().StringVar(&promptFlag, "prompt", "", "Message text")
	cmd.Flags().StringVar(&promptFile, "prompt-file", "", "Read the message from a UTF-8 text file")
	attach.Bind(cmd.Flags())
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Return immediately without waiting for completion")
	cmd.Flags().StringVar(&timeoutFlag, "timeout", "10m", "Maximum time to wait (e.g. 30s, 5m)")
	cmd.Flags().StringVar(&messageID, "message-id", "", "Client message ID; resending with the same ID delivers the message only once")
	cmd.Flags().StringVar(&behavior, "behavior", "", "For a running session: queue (default) waits for the turn to end, steer joins it, interrupt replaces it")
	cmd.Flags().BoolVar(&notify, "notify", false, "From a session ($KAJI_SESSION_ID set): get a message when the recipient finishes this work (default with --no-wait to a session you started)")
	return cmd
}

// sendMessage sends a message and returns the session with the ID the message has in the session's queue, "" when the session took it at once. Every message gets a client message ID, by which it is told from the others in the queue.
func sendMessage(ctx context.Context, cl *client.Client, req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, string, error) {
	if strings.TrimSpace(req.ClientMessageID) == "" {
		req.ClientMessageID = uuid.NewString()
	}
	sent, err := cl.SendMessage(ctx, req)
	return sent, queuedMessageID(sent, req.ClientMessageID, req.Text), err
}

// queuedMessageID finds a message in the session's queue by its client message ID, or by its text where that ID is not known: the caller has none for the first prompt of a new session, to which the daemon gives one of its own when the run has an idempotency key, and an older daemon drops that of a steered or interrupting message.
func queuedMessageID(a protocol.SessionSnapshot, clientMessageID, text string) string {
	clientMessageID = protocol.NormalizeClientMessageID(clientMessageID)
	for _, q := range slices.Backward(a.QueuedMessages) {
		if clientMessageID != "" && q.ClientMessageID == clientMessageID || (clientMessageID == "" || q.ClientMessageID == "") && strings.TrimSpace(q.Text) == strings.TrimSpace(text) {
			return q.ID
		}
	}
	return ""
}

// waitForSentMessage waits for the turn that answers a just-sent message. When the session could not take it at once the daemon queued the message (queuedID), so the first finish belongs to the earlier turn; it keeps waiting until the queued message has been dispatched and its own turn has ended, or until the daemon says that the message was withdrawn. The timeout covers the whole wait (0 means no limit), and onEvent, when set, receives the session's stream events meanwhile.
func waitForSentMessage(ctx context.Context, cl *client.Client, w *sessionWatch, sessionID, queuedID string, timeout time.Duration, onEvent func(protocol.SessionStreamEvent)) (waitOutcome, error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	dispatched := queuedID == ""
	for {
		remaining := timeout
		if !deadline.IsZero() {
			remaining = time.Until(deadline)
			if remaining <= 0 {
				snap, err := cl.GetSession(ctx, sessionID)
				if err != nil {
					return waitOutcome{}, err
				}
				return waitOutcome{Status: "timeout", Session: snap}, nil
			}
		}
		out, err := waitForSession(ctx, cl, w, sessionID, queuedID, remaining, onEvent)
		if err != nil || out.Status != "completed" && out.Status != "canceled" && out.Status != "error" || dispatched {
			return out, err
		}
		snap, err := cl.GetSession(ctx, sessionID)
		if err != nil {
			return waitOutcome{}, err
		}
		if !hasQueuedMessage(snap, queuedID) {
			// The message left the queue: wait once more for its own turn. This returns at once if that turn already ended or the message was withdrawn.
			dispatched = true
			continue
		}
		if snap.Status != protocol.SessionStatusRunning {
			// The earlier turn was stopped or failed without dispatching the queue, or the session may not start turns now, so this message only runs once the session gets work again.
			return waitOutcome{Status: "queued", Session: snap, QueuedID: queuedID}, nil
		}
	}
}

func hasQueuedMessage(a protocol.SessionSnapshot, id string) bool {
	for _, q := range a.QueuedMessages {
		if q.ID == id {
			return true
		}
	}
	return false
}

func NewWaitCmd() *cobra.Command {
	var timeoutFlag string
	cmd := &cobra.Command{
		Use:   "wait <session-id>",
		Short: "Wait for a session to finish",
		Long:  "Wait for a session to finish and print its answer. The exit code is not zero when the turn failed, was stopped or did not finish within --timeout.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			timeout, err := cmdutil.ParseDurationFlag("--timeout", timeoutFlag)
			if err != nil {
				return err
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			watch := newSessionWatch()
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
			defer dcancel()
			cl, err := cmdutil.DialClient(dctx, watch.handlers())
			if err != nil {
				return err
			}
			defer cl.Close()
			ag, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				return err
			}
			if status := blockedOn(ag); status != "" {
				return finishWait(describeWait(waitOutcome{Status: status, Session: ag}, ag.ID, timeout))
			}
			out, err := waitForSession(ctx, cl, watch, ag.ID, "", timeout, nil)
			if err != nil {
				return err
			}
			return finishWait(describeWait(out, ag.ID, timeout))
		},
	}
	cmd.Flags().StringVar(&timeoutFlag, "timeout", "", "Maximum wait time (e.g. 30s, 5m, or seconds). Default: no limit")
	return cmd
}

// --- logs / attach ---

func NewLogsCmd() *cobra.Command {
	var follow bool
	var tailFlag, filter, sinceFlag string
	cmd := &cobra.Command{
		Use:   "logs <session-id>",
		Short: "Print a session's timeline transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tail := -1
			if tailFlag != "" {
				n, err := strconv.Atoi(tailFlag)
				if err != nil || n < 0 {
					return fmt.Errorf("invalid --tail value: %s", tailFlag)
				}
				tail = n
			}
			var since time.Time
			if sinceFlag != "" {
				t, err := time.Parse(time.RFC3339, sinceFlag)
				if err != nil {
					return fmt.Errorf("invalid --since value %q: use a timestamp such as 2026-01-01T00:00:00Z", sinceFlag)
				}
				since = t
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			watch := newSessionWatch()
			handlers := client.EventHandlers{}
			if follow {
				if err := cmdutil.ValidateStreamFormat("logs --follow"); err != nil {
					return err
				}
				handlers = watch.handlers()
			}
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
			cl, err := cmdutil.DialClient(dctx, handlers)
			if err != nil {
				dcancel()
				return err
			}
			defer cl.Close()
			ag, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				dcancel()
				return err
			}
			rows, err := fetchAllTimeline(dctx, cl, ag.ID)
			dcancel()
			if err != nil {
				return err
			}
			jsonMode := cmdutil.OutputFormat() == cmdutil.FormatJSON
			if !follow {
				selected := selectRows(rows, since, filter, tail)
				items := make([]protocol.TimelineItem, len(selected))
				for i, r := range selected {
					items[i] = r.Item
				}
				cmdutil.PrintOutput(map[string]any{"sessionId": ag.ID, "items": items}, func() {
					if len(items) == 0 {
						fmt.Println("No activity to display.")
						return
					}
					for _, it := range items {
						if s := formatTimelineItem(it); s != "" {
							fmt.Println(s)
						}
					}
				})
				return nil
			}
			if tail < 0 {
				tail = 10
			}
			tw := newTimelineWriter(os.Stdout, filter, jsonMode, false)
			tw.writeHistory(selectRows(rows, since, filter, tail))
			// Remember every persisted row so live updates of older rows are not reprinted.
			tw.rememberRows(rows)
			notice := os.Stdout
			if jsonMode {
				notice = os.Stderr
			}
			fmt.Fprintf(notice, "\n--- Following logs (last %d entries; Ctrl+C to stop) ---\n\n", tail)
			return followSession(ctx, watch, ag.ID, func(ev protocol.SessionStreamEvent) {
				if ev.Type == protocol.StreamTimeline && !since.IsZero() && ev.Timestamp.Before(since) {
					return
				}
				tw.handle(ev)
			}, tw.closeChain)
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Follow log output (streaming)")
	cmd.Flags().StringVar(&tailFlag, "tail", "", "Show the last n entries")
	cmd.Flags().StringVar(&filter, "filter", "", "Filter by type: tools, text, errors, permissions, or an item type")
	cmd.Flags().StringVar(&sinceFlag, "since", "", "Show entries since an RFC 3339 timestamp")
	return cmd
}

// followSession forwards the session's stream events until Ctrl+C or disconnect.
func followSession(ctx context.Context, watch *sessionWatch, sessionID string, onEvent func(protocol.SessionStreamEvent), onStop func()) error {
	for {
		select {
		case <-ctx.Done():
			onStop()
			return nil
		case <-watch.notify:
			evs, discErr := watch.drain()
			for _, ev := range evs {
				if ev.stream != nil && ev.stream.SessionID == sessionID {
					onEvent(*ev.stream)
				}
			}
			if discErr != nil {
				onStop()
				return discErr
			}
		}
	}
}

func NewAttachCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "attach <session-id>",
		Short: "Attach to a session's live output stream",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.ValidateStreamFormat("attach"); err != nil {
				return err
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			watch := newSessionWatch()
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
			cl, err := cmdutil.DialClient(dctx, watch.handlers())
			if err != nil {
				dcancel()
				return err
			}
			defer cl.Close()
			ag, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				dcancel()
				return err
			}
			// With --json stdout carries one timeline row per line, as in logs --follow.
			jsonMode := cmdutil.OutputFormat() == cmdutil.FormatJSON
			notice := os.Stdout
			if jsonMode {
				notice = os.Stderr
			}
			fmt.Fprintf(notice, "Fetching history for session %s...\n(Press Ctrl+C to detach)\n\n", ag.ID)
			rows, err := fetchAllTimeline(dctx, cl, ag.ID)
			dcancel()
			tw := newTimelineWriter(os.Stdout, "", jsonMode, true)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to fetch existing timeline: %v\n", err)
			} else {
				tw.writeHistory(rows)
			}
			fmt.Fprintf(notice, "\nAttached to session %s.\n", ag.ID)
			err = followSession(ctx, watch, ag.ID, tw.handle, tw.closeChain)
			fmt.Fprintln(notice, "\nDetaching from session...")
			return err
		},
	}
}

// --- inspect ---

type sessionInspect struct {
	ID                 string                              `json:"id"`
	Title              string                              `json:"title"`
	Provider           string                              `json:"provider"`
	Model              string                              `json:"model"`
	Thinking           string                              `json:"thinking"`
	Mode               string                              `json:"mode"`
	Status             string                              `json:"status"`
	State              string                              `json:"state"`
	Finish             *protocol.SessionFinish             `json:"finish,omitempty"`
	Archived           bool                                `json:"archived"`
	Cwd                string                              `json:"cwd"`
	WorkspaceID        string                              `json:"workspaceId,omitempty"`
	ParentSessionID    string                              `json:"parentSessionId,omitempty"`
	Labels             map[string]string                   `json:"labels,omitempty"`
	LastError          string                              `json:"lastError,omitempty"`
	Recap              string                              `json:"recap,omitempty"`
	RecapAsk           string                              `json:"recapAsk,omitempty"`
	Usage              *protocol.SessionUsage              `json:"usage,omitempty"`
	Capabilities       *protocol.AgentCapabilityFlags      `json:"capabilities,omitempty"`
	AvailableModes     []protocol.SessionMode              `json:"availableModes,omitempty"`
	PendingPermissions []protocol.SessionPermissionRequest `json:"pendingPermissions,omitempty"`
	QueuedMessages     int                                 `json:"queuedMessages"`
	ProfileName        string                              `json:"profileName,omitempty"`
	SideChatOf         string                              `json:"sideChatOf,omitempty"`
	ReadOnly           bool                                `json:"readOnly,omitempty"`
	TurnStartedAt      *time.Time                          `json:"turnStartedAt,omitempty"`
	Activity           protocol.ActivityKind               `json:"activity"`
	WaitingOn          *protocol.SessionWaitingOn          `json:"waitingOn,omitempty"`
	AttentionReason    string                              `json:"attentionReason,omitempty"`
	AutoCompact        *protocol.AutoCompactSetting        `json:"autoCompact,omitempty"`
	CompactionCount    int                                 `json:"compactionCount,omitempty"`
	MoveProposal       *protocol.SessionMoveProposal       `json:"moveProposal,omitempty"`
	RuleProposals      []protocol.RuleProposal             `json:"ruleProposals,omitempty"`
	ProviderOptions    map[string]any                      `json:"providerOptions,omitempty"`
	Goal               *protocol.SessionGoal               `json:"goal,omitempty"`
	UsageLimit         *protocol.SessionUsageLimit         `json:"usageLimit,omitempty"`
	BackgroundWork     []protocol.BackgroundWorkItem       `json:"backgroundWork,omitempty"`
	Worker             *protocol.AgentWorker               `json:"worker,omitempty"`
	Persistence        *protocol.SessionPersistenceHandle  `json:"persistence,omitempty"`
	CreatedAt          time.Time                           `json:"createdAt"`
	UpdatedAt          time.Time                           `json:"updatedAt"`
}

func providerEntry(ctx context.Context, cl *client.Client, provider string) (protocol.ProviderSnapshotEntry, bool) {
	list, err := cl.ListProviders(ctx)
	if err != nil {
		return protocol.ProviderSnapshotEntry{}, false
	}
	for _, p := range list {
		if p.Provider == provider {
			return p, true
		}
	}
	return protocol.ProviderSnapshotEntry{}, false
}

func formatCost(usd float64) string {
	switch {
	case usd == 0:
		return "$0.00"
	case usd < 0.01:
		return fmt.Sprintf("$%.4f", usd)
	default:
		return fmt.Sprintf("$%.2f", usd)
	}
}

// usageLimitLabel says when a session stopped by its account usage limit goes on; "" when none stopped it.
func usageLimitLabel(l *protocol.SessionUsageLimit) string {
	switch {
	case l == nil:
		return ""
	case l.ResetAt == nil:
		return "reached, no reset time known"
	case l.AutoResume:
		return "reached, continues at " + l.ResetAt.Local().Format(time.RFC3339)
	}
	return "reached, resets at " + l.ResetAt.Local().Format(time.RFC3339)
}

// workerRows describe the process that runs the session's sessions.
func workerRows(w *protocol.AgentWorker, now time.Time) [][]string {
	if w == nil {
		return [][]string{{"Worker", "none; a turn starts one"}}
	}
	since := func(at *time.Time) string {
		if at == nil {
			return ""
		}
		return " for " + max(now.Sub(*at), 0).Round(time.Second).String()
	}
	process := fmt.Sprintf("PID %d", w.PID)
	if w.StartedAt != nil {
		process += ", started " + w.StartedAt.Format(time.RFC3339)
	}
	state := w.State
	switch w.State {
	case protocol.WorkerRunning:
		state += since(w.TurnStartedAt)
	case protocol.WorkerIdle:
		state += since(w.IdleSince)
	}
	build := w.Build
	if w.Outdated {
		build += " (the next turn starts a worker of the daemon's build)"
	}
	return [][]string{
		{"Worker", state}, {"Worker turn", cmdutil.OrDash(w.TurnID)}, {"Worker process", process}, {"Worker build", build},
		{"Worker daemon", fmt.Sprintf("%s, PID %d", w.DaemonVersion, w.DaemonPID)},
	}
}

func NewInspectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <session-id>",
		Short: "Show detailed information about a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			info := sessionInspect{
				ID: a.ID, Title: a.Title, Provider: a.Provider, Model: cmdutil.OrDash(a.Model),
				Thinking: a.ThinkingOption, Mode: a.Mode, Status: string(a.Status), State: sessionState(a), Finish: a.Finish, Archived: a.Archived,
				Cwd: a.Cwd, WorkspaceID: a.WorkspaceID, ParentSessionID: a.ParentSessionID, Labels: a.Labels,
				LastError: a.LastError, Usage: a.Usage, PendingPermissions: a.PendingPermissions,
				QueuedMessages: len(a.QueuedMessages), Persistence: a.Persistence,
				ProfileName: a.ProfileName, SideChatOf: a.SideChatOf, ReadOnly: a.ReadOnly, TurnStartedAt: a.TurnStartedAt, Activity: protocol.SessionActivity(a), WaitingOn: a.WaitingOn, AttentionReason: a.AttentionReason,
				AutoCompact: a.AutoCompact, CompactionCount: a.CompactionCount, MoveProposal: a.MoveProposal, RuleProposals: a.RuleProposals,
				ProviderOptions: a.ProviderOptions, Goal: a.Goal, UsageLimit: a.UsageLimit, BackgroundWork: a.BackgroundWork,
				CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
			}
			if r := a.CurrentRecap(); r != nil {
				info.Recap, info.RecapAsk = r.Text, r.Ask
			}
			if info.Thinking == "" {
				info.Thinking = "auto"
			}
			if info.Mode == "" {
				info.Mode = "default"
			}
			if p, ok := providerEntry(ctx, cl, a.Provider); ok {
				info.AvailableModes = p.Modes
			}
			if cl.ServerInfo().Features.AgentWorker {
				st, err := cl.AgentWorker(ctx, a.ID)
				if err != nil {
					return err
				}
				info.Worker = st.Worker
			}
			cmdutil.PrintOutput(info, func() {
				rows := [][]string{
					{"Id", info.ID}, {"Name", cmdutil.OrDash(info.Title)}, {"Provider", info.Provider},
					{"Model", info.Model}, {"Thinking", info.Thinking}, {"Mode", info.Mode},
					{"Status", stateLabel(a)}, {"Activity", cmdutil.OrDash(activityLabels[info.Activity])}, {"Archived", strconv.FormatBool(info.Archived)},
					{"Cwd", info.Cwd}, {"Workspace", cmdutil.OrDash(info.WorkspaceID)}, {"Parent", cmdutil.OrDash(info.ParentSessionID)},
				}
				for _, row := range [][]string{
					{"Turn", turnElapsed(a)}, {"WaitingFor", waitingLabel(a.WaitingOn)}, {"Unread", info.AttentionReason}, {"Profile", info.ProfileName}, {"SideChatOf", info.SideChatOf}, {"ReadOnly", readOnlyLabel(a)}, {"AskedFor", info.RecapAsk}, {"Recap", info.Recap},
					{"Options", cmdutil.OptionsLabel(info.ProviderOptions)}, {"Goal", goalLabel(info.Goal)}, {"UsageLimit", usageLimitLabel(info.UsageLimit)},
				} {
					if row[1] != "" {
						rows = append(rows, row)
					}
				}
				if a.WaitingOn != nil && len(a.WaitingOn.SessionIDs) > 0 {
					rows = append(rows, []string{"WaitsForSessions", strings.Join(a.WaitingOn.SessionIDs, ", ")})
				}
				if p := info.MoveProposal; p != nil {
					rows = append(rows, []string{"AsksToMove", strings.TrimSpace(cmdutil.FirstNonEmpty(p.HostName, p.HostID) + " " + p.Reason)})
				}
				for _, p := range info.RuleProposals {
					rows = append(rows, []string{"ProposesRule", cmdutil.OneLine(p.Text, 200)})
				}
				for _, w := range info.BackgroundWork {
					rows = append(rows, []string{"Background", strings.TrimSpace(w.ID + " " + w.Kind + " " + cmdutil.OneLine(cmdutil.FirstNonEmpty(w.Description, w.Command), 120))})
				}
				if info.CompactionCount > 0 {
					rows = append(rows, []string{"Compactions", strconv.Itoa(info.CompactionCount)})
				}
				if len(info.Labels) > 0 {
					keys := make([]string, 0, len(info.Labels))
					for k := range info.Labels {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					pairs := make([]string, len(keys))
					for i, k := range keys {
						pairs[i] = k + "=" + info.Labels[k]
					}
					rows = append(rows, []string{"Labels", strings.Join(pairs, ", ")})
				}
				if info.Usage != nil {
					rows = append(rows, []string{"Usage", fmt.Sprintf("in %d · out %d · cached %d · %s",
						info.Usage.InputTokens, info.Usage.OutputTokens, info.Usage.CachedInputTokens, formatCost(info.Usage.TotalCostUSD))})
				}
				if len(info.AvailableModes) > 0 {
					ids := make([]string, len(info.AvailableModes))
					for i, m := range info.AvailableModes {
						ids[i] = m.ID
					}
					rows = append(rows, []string{"Modes", strings.Join(ids, ", ")})
				}
				for _, p := range info.PendingPermissions {
					rows = append(rows, []string{"Permission", p.ID + " " + p.ToolName})
				}
				if info.QueuedMessages > 0 {
					rows = append(rows, []string{"Queued", strconv.Itoa(info.QueuedMessages)})
				}
				if info.LastError != "" {
					rows = append(rows, []string{"Error", cmdutil.OneLine(info.LastError, 200)})
				}
				if info.Persistence != nil {
					rows = append(rows, []string{"Session", info.Persistence.Provider + ":" + info.Persistence.ProviderSessionID})
				}
				if cl.ServerInfo().Features.AgentWorker {
					rows = append(rows, workerRows(info.Worker, time.Now())...)
				}
				rows = append(rows,
					[]string{"CreatedAt", info.CreatedAt.Format(time.RFC3339)},
					[]string{"UpdatedAt", info.UpdatedAt.Format(time.RFC3339)})
				cmdutil.PrintTable([]string{"KEY", "VALUE"}, rows)
			})
			return nil
		},
	}
}

// --- delete / archive / mode / update / import / reload / detach ---

func NewDeleteSessionCmd() *cobra.Command {
	var all bool
	var cwd string
	cmd := &cobra.Command{
		Use:   "delete [session-id]",
		Short: "Delete a session (interrupts it if running, then hard-deletes)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && !all && cwd == "" {
				return errors.New("session ID required unless --all or --cwd is specified")
			}
			if len(args) > 0 && (all || cwd != "") {
				return errors.New("pass either a session ID or --all/--cwd, not both")
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			var targets []protocol.SessionSnapshot
			if len(args) == 1 {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				targets = append(targets, a)
			} else {
				list, err := cl.ListSessions(ctx, "", true)
				if err != nil {
					return err
				}
				root := ""
				if cwd != "" {
					if root, err = cmdutil.WorkingDir(cwd); err != nil {
						return err
					}
				}
				for _, a := range list {
					if root == "" || isSameOrDescendant(root, a.Cwd) {
						targets = append(targets, a)
					}
				}
			}
			type deleted struct {
				SessionID string `json:"sessionId"`
				Status    string `json:"status"`
			}
			var results []deleted
			for _, a := range targets {
				if err := cl.DeleteSession(ctx, a.ID); err != nil {
					return fmt.Errorf("delete %s: %w", a.ID, err)
				}
				results = append(results, deleted{SessionID: a.ID, Status: "deleted"})
			}
			cmdutil.PrintOutput(results, func() {
				if len(results) == 0 {
					fmt.Println("No sessions to delete.")
					return
				}
				for _, r := range results {
					fmt.Printf("Deleted %s\n", r.SessionID)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Delete all sessions")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Delete all sessions in this directory or below")
	return cmd
}

func NewArchiveSessionCmd() *cobra.Command {
	var force, unarchive bool
	cmd := &cobra.Command{
		Use:   "archive <session-id>",
		Short: "Archive a session (soft-delete)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			if !unarchive && a.Status == protocol.SessionStatusRunning {
				if !force {
					return fmt.Errorf("session %s is running; use --force to interrupt it and archive", a.ID)
				}
				if err := cl.AbortSession(ctx, a.ID); err != nil {
					return err
				}
			}
			saved, err := cl.ArchiveSession(ctx, a.ID, !unarchive)
			if err != nil {
				return err
			}
			status := "archived"
			if unarchive {
				status = "unarchived"
			}
			cmdutil.PrintOutput(map[string]any{"sessionId": saved.ID, "status": status}, func() {
				fmt.Printf("%s %s\n", strings.ToUpper(status[:1])+status[1:], saved.ID)
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Interrupt a running session before archiving")
	cmd.Flags().BoolVar(&unarchive, "undo", false, "Unarchive the session instead")
	return cmd
}

func newModeCmd() *cobra.Command {
	var list bool
	cmd := &cobra.Command{
		Use:   "mode <session-id> [mode]",
		Short: "Change a session's operational mode (or --list the available modes)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !list && (len(args) < 2 || strings.TrimSpace(args[1]) == "") {
				return errors.New("mode argument required unless --list is specified")
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			if list {
				p, _ := providerEntry(ctx, cl, a.Provider)
				modes := p.Modes
				cmdutil.PrintOutput(modes, func() {
					rows := make([][]string, len(modes))
					for i, m := range modes {
						id := m.ID
						if m.ID == a.Mode {
							id += " *"
						}
						rows[i] = []string{id, m.Label, cmdutil.OrDash(m.Description)}
					}
					cmdutil.PrintTable([]string{"MODE", "LABEL", "DESCRIPTION"}, rows)
				})
				return nil
			}
			mode := strings.TrimSpace(args[1])
			saved, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: a.ID, Mode: mode})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]any{"sessionId": saved.ID, "mode": saved.Mode}, func() {
				fmt.Printf("%s mode set to %s\n", saved.ID, saved.Mode)
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&list, "list", false, "List the modes available for this session's provider")
	return cmd
}

func newUpdateSessionCmd() *cobra.Command {
	var name, provider, model, thinking string
	var labels, options []string
	var resetName, readOnly bool
	cmd := &cobra.Command{
		Use:   "update <session-id>",
		Short: "Update a session's name, provider, model, thinking option, provider options or labels",
		Long:  "Update a session's name, provider, model, thinking option, provider options or labels. A session that changes its provider keeps its conversation, takes the new provider's default model unless --model names one, and keeps its mode when the new provider has it. While a turn runs, the change applies to the next one.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.UpdateSessionRequest{ResetTitle: resetName}
			if resetName && cmd.Flags().Changed("name") {
				return errors.New("pass either --name or --reset-name")
			}
			if cmd.Flags().Changed("name") {
				if strings.TrimSpace(name) == "" {
					return errors.New("--name cannot be empty")
				}
				req.Title = strings.TrimSpace(name)
			}
			if cmd.Flags().Changed("thinking") {
				if strings.TrimSpace(thinking) == "" {
					return errors.New("--thinking cannot be empty")
				}
				req.ThinkingOption = strings.TrimSpace(thinking)
			}
			if cmd.Flags().Changed("provider") {
				if req.Provider, req.Model = cmdutil.SplitProviderModel(provider); req.Provider == "" {
					return errors.New("--provider cannot be empty")
				}
			}
			if cmd.Flags().Changed("model") {
				if req.Model = strings.TrimSpace(model); req.Model == "" {
					return errors.New("--model cannot be empty")
				}
			}
			if cmd.Flags().Changed("read-only") {
				req.ReadOnly = &readOnly
			}
			timeout := cmdutil.RequestTimeout
			runs := req.Provider != "" || req.Model != "" || req.ThinkingOption != "" || len(options) > 0
			if runs {
				timeout = cmdutil.ProviderCheckTimeout
			}
			lbls, err := parseKeyValues("--label", labels)
			if err != nil {
				return err
			}
			req.Labels = lbls
			if req.Title == "" && !req.ResetTitle && !runs && len(req.Labels) == 0 && req.ReadOnly == nil {
				return errors.New("nothing to update: pass --name, --reset-name, --provider, --model, --thinking, --option, --label or --read-only")
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			req.SessionID = a.ID
			if runs {
				if err := checkSessionChange(ctx, cl, a, &req, options); err != nil {
					return err
				}
			}
			saved, err := cl.UpdateSession(ctx, req)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(saved, func() { fmt.Printf("Updated %s\n", saved.ID) })
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "New display name")
	cmd.Flags().BoolVar(&resetName, "reset-name", false, "Go back to the name cut from the first prompt, which Kaji may regenerate")
	cmd.Flags().StringVar(&provider, "provider", "", "Provider or provider/model to go on with (see kaji provider ls)")
	cmd.Flags().StringVar(&model, "model", "", "Model ID (see kaji provider models)")
	cmd.Flags().StringVar(&thinking, "thinking", "", "Thinking option ID")
	cmd.Flags().StringArrayVar(&options, "option", nil, "Provider option key=value, on or off for a toggle; key= takes it away (repeatable; see kaji provider models --options)")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Add or set label key=value (repeatable or comma-separated; key= removes it)")
	cmd.Flags().BoolVar(&readOnly, "read-only", false, "Hold a side chat to reading, or let it change files and run commands with --read-only=false")
	return cmd
}

// readOnlyLabel says whether a side chat only reads; other sessions have no such line.
func readOnlyLabel(a protocol.SessionSnapshot) string {
	if a.SideChatOf == "" {
		return ""
	}
	return strconv.FormatBool(a.ReadOnly)
}

// checkSessionChange checks the provider, model, thinking option and provider options of req against the catalog and adds what goes with them: on another provider its default model, and its default mode when it does not have the session's; on another model its default thinking option when it does not have the session's.
func checkSessionChange(ctx context.Context, cl *client.Client, a protocol.SessionSnapshot, req *protocol.UpdateSessionRequest, options []string) error {
	switched := req.Provider != "" && req.Provider != a.Provider
	p, err := cmdutil.FindProvider(ctx, cl, cmdutil.FirstNonEmpty(req.Provider, a.Provider))
	if err != nil {
		return err
	}
	if switched {
		if err := cmdutil.CheckProviderReady(p); err != nil {
			return err
		}
	}
	needsDefaults := switched || req.Model != ""
	if needsDefaults {
		// The defaults below come from the catalog, and the models known before it is there are only guesses.
		p = cmdutil.WithCatalog(ctx, cl, p)
	}
	choice := cmdutil.ProviderChoice{Model: req.Model, Thinking: req.ThinkingOption, Options: options, RemoveOptions: true, Dir: a.Cwd, CatalogAsked: needsDefaults}
	if !switched {
		choice.CurrentModel = a.Model
	}
	if req.ProviderOptions, err = cmdutil.CheckProviderChoice(ctx, cl, p, choice); err != nil {
		return err
	}
	if !needsDefaults {
		return nil
	}
	i := slices.IndexFunc(p.Models, func(m protocol.AgentModelDefinition) bool {
		if req.Model == "" {
			return m.IsDefault && !p.CatalogPending
		}
		return m.ID == req.Model || slices.Contains(m.Aliases, req.Model)
	})
	if i >= 0 {
		m := p.Models[i]
		req.Model = cmdutil.FirstNonEmpty(req.Model, m.ID)
		if req.ThinkingOption == "" && a.ThinkingOption != "" {
			req.ThinkingOption = m.DefaultThinkingOptionID
			if slices.ContainsFunc(m.ThinkingOptions, func(o protocol.AgentSelectOption) bool { return o.ID == a.ThinkingOption }) {
				req.ThinkingOption = a.ThinkingOption
			}
		}
	}
	if switched && a.Mode != "" && len(p.Modes) > 0 && protocol.ResolveSessionMode(p.Modes, a.Mode) == "" {
		req.Mode = cmdutil.FirstNonEmpty(p.DefaultModeID, p.Modes[0].ID)
	}
	return nil
}

func NewImportCmd() *cobra.Command {
	var provider, cwd, title string
	var labels []string
	cmd := &cobra.Command{
		Use:   "import <provider-session-id>",
		Short: "Import an existing provider session as a Kaji session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			providerSessionID := strings.TrimSpace(args[0])
			if providerSessionID == "" {
				return errors.New("provider session ID is required")
			}
			if strings.TrimSpace(provider) == "" {
				return errors.New("--provider is required")
			}
			lbls, err := parseKeyValues("--label", labels)
			if err != nil {
				return err
			}
			if cwd, err = cmdutil.WorkingDir(cwd); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if title == "" {
				if sessions, err := cl.ListProviderSessions(ctx, cwd); err == nil {
					for _, s := range sessions {
						if s.Provider == provider && s.ProviderSessionID == providerSessionID {
							title = s.Title
							break
						}
					}
				}
			}
			ws, err := workspaceForDir(ctx, cl, cwd)
			if err != nil {
				return err
			}
			ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{
				WorkspaceID: ws.ID,
				Cwd:         cwd,
				Config:      protocol.SessionConfig{Provider: provider, Title: title, Labels: lbls},
				ResumeFrom:  &protocol.SessionPersistenceHandle{Provider: provider, ProviderSessionID: providerSessionID},
			})
			if err != nil {
				return err
			}
			printRunResult(toRunResult(ag, "created"))
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "Agent provider ID (required)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Working directory of the session (default: current)")
	cmd.Flags().StringVar(&title, "title", "", "Session title (default: the provider session's title)")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Label key=value (repeatable)")
	return cmd
}

// workspaceForDir reuses an active workspace rooted at dir, or registers a new local workspace for it.
func workspaceForDir(ctx context.Context, cl *client.Client, dir string) (protocol.Workspace, error) {
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return protocol.Workspace{}, err
	}
	for _, w := range list {
		if !w.Archived && filepath.Clean(w.Cwd) == filepath.Clean(dir) {
			return w, nil
		}
	}
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir})
	if err != nil {
		return protocol.Workspace{}, err
	}
	return resp.Workspace, nil
}

func newReloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reload <session-id>",
		Short: "Reload a session (restarts its provider session)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			res, err := cl.ReloadSession(ctx, a.ID)
			if err != nil {
				return err
			}
			out := map[string]any{"sessionId": res.Session.ID, "status": "reloaded", "timelineSize": res.TimelineSize}
			cmdutil.PrintOutput(out, func() {
				cmdutil.PrintTable([]string{"SESSION ID", "STATUS", "TIMELINE"}, [][]string{{res.Session.ID, "reloaded", strconv.Itoa(res.TimelineSize)}})
			})
			return nil
		},
	}
}

func newDetachCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "detach <session-id>",
		Short: "Make a subagent independent without stopping or moving it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			prev := a.ParentSessionID
			if prev != "" {
				if a, err = cl.DetachSession(ctx, a.ID); err != nil {
					return err
				}
			}
			out := map[string]any{"sessionId": a.ID, "status": "detached", "previousParentSessionId": prev}
			cmdutil.PrintOutput(out, func() {
				if prev == "" {
					fmt.Printf("%s has no parent session\n", a.ID)
					return
				}
				fmt.Printf("Detached %s from %s\n", a.ID, prev)
			})
			return nil
		},
	}
}

// NewSessionCmd builds `kaji session`; `kaji session`, its name before sessions were called that, keeps working as an alias.
func NewSessionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "session", Short: "Session management commands"}
	cmd.AddCommand(
		NewListSessionsCmd("ls"), NewRunCmd(), NewImportCmd(), NewAttachCmd(), NewLogsCmd(),
		NewStopCmd(), NewDeleteSessionCmd(), NewSendCmd(), NewInspectCmd(), NewWaitCmd(),
		newModeCmd(), NewArchiveSessionCmd(), newReloadCmd(), newResumeCmd(), newLimitsCmd(), newDetachCmd(), newUpdateSessionCmd(),
	)
	cmd.AddCommand(newSessionBackgroundCmd(), newSessionSubagentsCmd(), newSessionGoalCmd(), newSessionProgressCmd(), newSessionCompactCmd(), newSessionTitleCmd(), newSessionReadCmd(), newSessionMuteCmd())
	cmd.AddCommand(newSessionMoveCmd(protocol.SessionMoveModeMove), newSessionMoveCmd(protocol.SessionMoveModeCopy))
	cmd.AddCommand(newSessionPromptsCmd(), newSessionRewindCmd(), newSessionForkCmd(), newSessionExportCmd(), newSessionSideChatCmd(), newSessionQueueCmd(), newSessionLaterCmd(), newSessionAutoCompactCmd(), newSessionMarkReadCmd(), newSessionMarkUnreadCmd(), newSessionMovesCmd(), newSessionBriefCmd(), newSessionFilesCmd(), newSessionPreferencesCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}
