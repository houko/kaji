//go:build !js

package projectcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/spf13/cobra"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// deployLimit leaves a slow platform time for the three requests of a rollback, each of which has a limit of its own.
	deployLimit = 25 * time.Minute
	// deployReconnect is how long a deploy or logs wait for the daemon after losing the connection to it.
	deployReconnect = 2 * time.Minute
	// deployInterrupt is how long an interrupted deploy waits for the daemon, which gives back what it holds on a platform before it says that it stopped.
	deployInterrupt = 15 * time.Second
)

func NewDeployCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Deploy a workspace's app, see how it runs and roll it back",
		Long:  "Deploy the app that " + protocol.DeployFile + " at the root of a workspace describes. The daemon reads that file and holds the credentials. Agents can plan and look, but only a person can apply, roll back or destroy.",
	}
	cmd.AddCommand(newDeployTargetsCmd(), newDeployPlanCmd(), newDeployApplyCmd(), newDeployStatusCmd(), newDeployReleasesCmd(), newDeployRollbackCmd(), newDeployLogsCmd(), newDeployDestroyCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func deployWorkspaceFlag(cmd *cobra.Command, id *string) {
	cmdutil.NamedVar(cmd.Flags(), id, "workspace", "Workspace ID (default: the workspace of the current directory)")
}

// deployImageFlag refuses an empty image: a script passes one when the step that built it gave none, and the image in the file may be older than what runs.
func deployImageFlag(cmd *cobra.Command, image *string) {
	cmdutil.NamedVar(cmd.Flags(), image, "image", "Deploy this image instead of the one in "+protocol.DeployFile)
}

func deployAdoptFlag(cmd *cobra.Command, app *string) {
	cmdutil.NamedVar(cmd.Flags(), app, "adopt", "Take over the app of this name, which something else created")
}

// howToAdopt adds the flag to an error that says that something else created the app, unless the flag would not help.
func howToAdopt(err error, target protocol.DeployTargetRequest) error {
	if errors.Is(err, deployer.ErrAdoptable) {
		return fmt.Errorf("%w\nTo take it over, add --adopt with the name of the app, and read the plan before you apply it. To see the name: kaji deploy targets --workspace %s%s", err, target.WorkspaceID, cmdutil.OnArg())
	}
	return err
}

// withDeploys connects to a daemon that can deploy and finds the workspace.
func withDeploys(workspaceID string, fn func(ctx context.Context, cl *client.Client, workspaceID string) error) error {
	return cmdutil.WithClient(deployLimit, func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.Deploy {
			return errors.New("this daemon cannot deploy, update it")
		}
		ws, err := cmdutil.ResolveCurrentWorkspace(ctx, cl, workspaceID)
		if err != nil {
			return err
		}
		return fn(ctx, cl, ws.ID)
	})
}

func newDeployTargetsCmd() *cobra.Command {
	var wsID string
	cmd := &cobra.Command{
		Use:   "targets",
		Short: "List the places the workspace can be deployed to",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDeploys(wsID, func(ctx context.Context, cl *client.Client, id string) error {
				p, err := cl.DeployProject(ctx, id)
				if err != nil {
					return err
				}
				var names []string
				var rows [][]string
				for _, t := range p.Targets {
					names = append(names, t.Name)
					rows = append(rows, []string{t.Name, p.AppName(t), t.Platform, t.Destination})
				}
				cmdutil.PrintOutputIDs(p, names, func() {
					if !p.Found {
						fmt.Println("This workspace has no " + protocol.DeployFile + " at its root")
						return
					}
					cmdutil.PrintTable([]string{"TARGET", "APP", "PLATFORM", "DEPLOYS TO"}, rows)
				})
				return nil
			})
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	return cmd
}

func newDeployPlanCmd() *cobra.Command {
	var wsID, image, adopt string
	cmd := &cobra.Command{
		Use:   "plan <target>",
		Short: "Show what a deploy would change, and change nothing",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDeploys(wsID, func(ctx context.Context, cl *client.Client, id string) error {
				req := protocol.DeployPlanRequest{DeployTargetRequest: protocol.DeployTargetRequest{WorkspaceID: id, Target: args[0]}, Kind: protocol.DeployPlanDeploy, Image: image, Adopt: adopt}
				plan, err := cl.DeployPlan(ctx, req)
				if err != nil {
					return howToAdopt(err, req.DeployTargetRequest)
				}
				cmdutil.PrintOutput(plan, func() { fmt.Print(describeDeployPlan(plan, "")) })
				return nil
			})
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	deployImageFlag(cmd, &image)
	deployAdoptFlag(cmd, &adopt)
	return cmd
}

func newDeployApplyCmd() *cobra.Command {
	var wsID, image, adopt string
	var yes bool
	cmd := &cobra.Command{
		Use:   "apply <target>",
		Short: "Show the plan, ask, then deploy and wait until the app is healthy",
		Long:  "Show the plan, ask, then deploy and wait until the app is healthy. Ctrl+C stops the deploy where it is. If the connection is lost, the daemon goes on. A deploy that waits for somebody, such as for a pull request to be merged, ends with an error that says so; run the same command again to wait for the app.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeDeploy("apply", wsID, args[0], protocol.DeployPlanRequest{Kind: protocol.DeployPlanDeploy, Image: image, Adopt: adopt}, yes)
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	deployImageFlag(cmd, &image)
	deployAdoptFlag(cmd, &adopt)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Deploy without asking for confirmation")
	return cmd
}

func newDeployRollbackCmd() *cobra.Command {
	var wsID string
	var yes bool
	cmd := &cobra.Command{
		Use:   "rollback <target> [release]",
		Short: "Go back to an earlier release (default: the last healthy one before the current one)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.DeployPlanRequest{Kind: protocol.DeployPlanRollback}
			if len(args) == 2 {
				// An unset variable in a script must not pick another release than the one it was to name.
				if req.Release = strings.TrimSpace(args[1]); req.Release == "" {
					return errors.New("the release is empty: name one, or leave it out to go back to the last healthy one")
				}
			}
			return changeDeploy("rollback", wsID, args[0], req, yes)
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Roll back without asking for confirmation")
	return cmd
}

func newDeployDestroyCmd() *cobra.Command {
	var wsID string
	var yes bool
	cmd := &cobra.Command{
		Use:   "destroy <target>",
		Short: "Remove the app from a target, after you type its name",
		Long:  "Remove the app from a target, after you type its name. On Fly.io and Railway this also removes what others added to the app.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeDeploy("destroy", wsID, args[0], protocol.DeployPlanRequest{Kind: protocol.DeployPlanDestroy}, yes)
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Destroy without asking for the app's name")
	return cmd
}

// deployOutcome is what a command that changes a target prints as data.
type deployOutcome struct {
	Plan    protocol.DeployPlan    `json:"plan"`
	Release string                 `json:"release,omitempty"` // the one a rollback goes back to
	Events  []protocol.DeployEvent `json:"events"`
	Applied bool                   `json:"applied"`           // everything was done and runs
	Pending string                 `json:"pending,omitempty"` // everything was done, and this is what it waits for before it runs
}

// changeDeploy shows the plan that req asks for, lets a person confirm it and carries it out.
func changeDeploy(verb, workspaceID, target string, req protocol.DeployPlanRequest, yes bool) error {
	// This does not ask whether the session belongs to the daemon in use, so --on, --host and --home are no way around it.
	if os.Getenv("KAJI_SESSION_ID") != "" {
		return fmt.Errorf("kaji deploy %s does not work inside a Kaji session, also not with --yes: a person has to apply the plan, in Kaji's Deploy tab or in a terminal", verb)
	}
	out := deployOutcome{Events: []protocol.DeployEvent{}}
	if err := withDeploys(workspaceID, func(ctx context.Context, cl *client.Client, id string) (err error) {
		req.DeployTargetRequest = protocol.DeployTargetRequest{WorkspaceID: id, Target: target}
		if req.Kind == protocol.DeployPlanRollback && req.Release == "" {
			if req.Release, err = lastHealthyRelease(ctx, cl, req.DeployTargetRequest); err != nil {
				return err
			}
		}
		out.Release = req.Release
		if out.Plan, err = cl.DeployPlan(ctx, req); req.Kind == protocol.DeployPlanDeploy {
			// With the other two it would only change or delete what others made.
			err = howToAdopt(err, req.DeployTargetRequest)
		}
		return err
	}); err != nil {
		return err
	}

	// The confirmation waits for a person, so it holds no connection. The daemon keeps the plan and applies exactly what was shown.
	quiet := cmdutil.StructuredOutput() || cmdutil.FlagQuiet
	ask := !yes && len(out.Plan.Changes) > 0
	if ask || !quiet {
		fmt.Fprint(os.Stderr, describeDeployPlan(out.Plan, out.Release))
	}
	switch {
	case ask && req.Kind == protocol.DeployPlanDestroy:
		if cmdutil.Ask("Type the app's name to destroy it ["+out.Plan.App+"]") != out.Plan.App {
			return errors.New("nothing was changed: that is not the name of the app")
		}
	case ask && !cmdutil.Confirm("Apply these changes?"):
		return errors.New("nothing was changed")
	}

	ctx, stop := cmdutil.SignalContext()
	defer stop()
	var link deployLink
	defer link.close()
	defer context.AfterFunc(ctx, func() {
		stop()
		fmt.Fprintln(os.Stderr, "Stopping. Press Ctrl+C again to leave without waiting for the daemon.")
		// The daemon is told as long as there is a way to it, and a script does not press Ctrl+C again.
		time.AfterFunc(deployInterrupt, link.close)
	})()
	err := client.DeployApplyOver(ctx, link.connect, protocol.DeployApplyRequest{WorkspaceID: req.WorkspaceID, Target: target, PlanID: out.Plan.ID}, func(e protocol.DeployEvent) {
		out.Events = append(out.Events, e)
		if e.Message == "" && e.Undone && e.Change >= 0 && e.Change < len(out.Plan.Changes) {
			// The line that said it was done is still on the screen.
			change := out.Plan.Changes[e.Change]
			e.Message = "undone: " + change.Action + " " + change.Resource
		}
		if e.Message != "" && !quiet {
			fmt.Fprintln(os.Stderr, e.Message)
		}
	})
	if errors.Is(err, deployer.ErrPending) {
		out.Pending = strings.TrimSuffix(err.Error(), ": "+deployer.ErrPending.Error())
	}
	if out.Applied = err == nil; out.Applied || cmdutil.StructuredOutput() {
		cmdutil.PrintOutput(out, func() { fmt.Println("Done.") })
	}

	failed, _ := errors.AsType[*protocol.DeployError](err)
	switch {
	case failed != nil && out.Pending == "" && (failed.Code == protocol.DeployErrCanceled || ctx.Err() != nil):
		rest := "changes already made stay, and the platform may go on with the rollout; run the same command again to complete it"
		switch req.Kind {
		case protocol.DeployPlanRollback:
			// Without a name, the next rollback could go back one release further.
			rest = "changes already made stay, and the platform may go on with the rollout; run rollback again and name release " + req.Release + " to complete it"
		case protocol.DeployPlanDestroy:
			rest = "part of it may be gone already; run the same command again to remove the rest"
		}
		if failed.Code != protocol.DeployErrCanceled {
			// It says more than that it was stopped, such as what may still run.
			rest += "\n" + failed.Message
		}
		return errors.New("stopped: " + rest)
	case errors.Is(err, client.ErrDeployNotStopped):
		return errors.New("the daemon did not say that it stopped, so it may still make the changes; see kaji deploy status " + target + " --workspace " + req.WorkspaceID + cmdutil.OnArg())
	case out.Pending != "":
		again := "run the same command again to wait for it"
		if req.Kind == protocol.DeployPlanRollback {
			again = "run rollback again and name release " + req.Release + " to wait for it"
		}
		return fmt.Errorf("not deployed yet: %s\nThe changes are made; %s", out.Pending, again)
	case errors.Is(err, deployer.ErrStale):
		return fmt.Errorf("%w\nRun the command again to see the new plan", err)
	}
	return err
}

// lastHealthyRelease picks the release a person means by "go back": the newest one that worked before the current one. If a newer one failed and the current one still serves, it is the current one.
func lastHealthyRelease(ctx context.Context, cl *client.Client, target protocol.DeployTargetRequest) (string, error) {
	releases, err := cl.DeployReleases(ctx, target)
	if err != nil {
		return "", err
	}
	current := slices.IndexFunc(releases, func(r protocol.DeployRelease) bool { return r.Current })
	from := current + 1
	if current >= 0 { // the newer one may not be in the list, as when Argo CD could not deploy it
		status, err := cl.DeployStatus(ctx, target)
		if err != nil {
			return "", err
		}
		if status.NewerFailed {
			from = current
		}
	}
	for _, r := range releases[from:] {
		if r.Healthy && r.NoRollback == "" {
			return r.ID, nil
		}
	}
	return "", errors.New("no earlier release is known to be healthy; see kaji deploy releases " + target.Target + " --workspace " + target.WorkspaceID + cmdutil.OnArg() + " and name one")
}

// describeDeployPlan is the plan as a person confirms it. The daemon has masked the secrets in it and escaped what could hide a part of it.
func describeDeployPlan(p protocol.DeployPlan, release string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s -> %s\n", p.App, p.Destination)
	if release != "" {
		fmt.Fprintf(&b, "back to release %s\n", release)
	}
	for _, w := range p.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	switch {
	case len(p.Changes) > 0:
	case p.NotRunning:
		b.WriteString("Nothing to change, but it does not run yet.\n")
	default:
		b.WriteString("Nothing to change.\n")
	}
	for _, change := range p.Changes {
		fmt.Fprintf(&b, "%s %s\n", change.Action, change.Resource)
		for _, f := range change.Fields {
			value := f.Old + " -> " + f.New
			switch {
			case f.Old == "":
				value = f.New
			case f.New == "":
				value = f.Old + " -> (removed)"
			}
			if f.Drift {
				value += "  (the old value was set by someone else)"
			}
			fmt.Fprintf(&b, "  %s: %s\n", f.Path, value)
		}
	}
	return b.String()
}

// deployLink holds the connections of a command that goes on when one is lost.
type deployLink struct {
	mu     sync.Mutex
	conns  []*client.Client
	closed bool
}

func (l *deployLink) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	for _, cl := range l.conns {
		_ = cl.Close()
	}
}

func (l *deployLink) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// connect is a client.GitHostConnect. The first connection is tried once, and one that was lost is replaced as soon as the daemon answers.
func (l *deployLink) connect(ctx context.Context, lost *client.Client) (*client.Client, error) {
	if lost != nil {
		fmt.Fprintln(os.Stderr, "Lost the connection to the daemon, connecting again")
	}
	giveUp := time.Now().Add(deployReconnect)
	for {
		if l.isClosed() {
			return nil, client.ErrConnectionLost
		}
		dial, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
		cl, err := cmdutil.DialClient(dial, client.EventHandlers{})
		cancel()
		if err == nil {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.closed {
				_ = cl.Close()
				return nil, client.ErrConnectionLost
			}
			l.conns = append(l.conns, cl)
			return cl, nil
		}
		if lost == nil || time.Now().After(giveUp) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func newDeployStatusCmd() *cobra.Command {
	var wsID string
	cmd := &cobra.Command{
		Use:   "status <target>",
		Short: "Show what runs on a target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDeploys(wsID, func(ctx context.Context, cl *client.Client, id string) error {
				s, err := cl.DeployStatus(ctx, protocol.DeployTargetRequest{WorkspaceID: id, Target: args[0]})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(s, func() {
					if s.State == protocol.DeployAbsent {
						fmt.Println(s.State)
						return
					}
					fmt.Printf("%s, %d of %d ready\n", s.State, s.Ready, s.Wanted)
					fmt.Printf("image    %s\nrelease  %s\n", cmdutil.OrDash(s.Image), cmdutil.OrDash(s.Release))
					if s.NewerFailed {
						fmt.Println("         a newer release failed, and this one still serves")
					}
					for _, u := range s.URLs {
						fmt.Println("url      " + u)
					}
					for _, p := range s.Problems {
						fmt.Println("problem  " + p)
					}
				})
				return nil
			})
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	return cmd
}

func newDeployReleasesCmd() *cobra.Command {
	var wsID string
	cmd := &cobra.Command{
		Use:   "releases <target>",
		Short: "List the releases of a target, newest first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDeploys(wsID, func(ctx context.Context, cl *client.Client, id string) error {
				releases, err := cl.DeployReleases(ctx, protocol.DeployTargetRequest{WorkspaceID: id, Target: args[0]})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(releases, func() {
					rows := make([][]string, len(releases))
					for i, r := range releases {
						var notes []string
						if r.Current {
							notes = append(notes, "current")
						}
						if r.Healthy {
							notes = append(notes, "healthy")
						}
						if r.NoRollback != "" {
							notes = append(notes, "no rollback: "+r.NoRollback)
						}
						rows[i] = []string{r.ID, r.Time.Local().Format(time.DateTime), cmdutil.OrDash(r.Image), strings.Join(notes, ", ")}
					}
					cmdutil.PrintTable([]string{"RELEASE", "TIME", "IMAGE", "NOTES"}, rows)
				})
				return nil
			})
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	return cmd
}

func newDeployLogsCmd() *cobra.Command {
	var wsID, since string
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs <target>",
		Short: "Print the output of the app on a target",
		Long:  "Print the output of the app on a target. With --follow keep going until Ctrl+C. With --json each line is one document.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.ValidateStreamFormat("deploy logs"); err != nil {
				return err
			}
			age, err := cmdutil.ParseDurationFlag("--since", since)
			if err != nil {
				return err
			}
			req := protocol.DeployLogsRequest{Follow: follow}
			if age > 0 {
				req.Since = time.Now().Add(-age)
			}
			if err := withDeploys(wsID, func(_ context.Context, _ *client.Client, id string) error {
				req.DeployTargetRequest = protocol.DeployTargetRequest{WorkspaceID: id, Target: args[0]}
				return nil
			}); err != nil {
				return err
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			var link deployLink
			defer link.close()
			for line, err := range client.DeployLogsOver(ctx, link.connect, req) {
				switch {
				case err != nil && ctx.Err() != nil:
					if follow {
						// Ctrl+C is how a follow ends.
						return nil
					}
					return errors.New("interrupted")
				case err != nil:
					return err
				case cmdutil.StructuredOutput():
					b, _ := json.Marshal(line)
					fmt.Println(string(b))
				case line.Instance != "":
					fmt.Println(line.Instance + " " + line.Text)
				default:
					fmt.Println(line.Text)
				}
			}
			return nil
		},
	}
	deployWorkspaceFlag(cmd, &wsID)
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Keep printing new lines")
	cmd.Flags().StringVar(&since, "since", "", "Only lines newer than this, such as 10m or 1d")
	return cmd
}
