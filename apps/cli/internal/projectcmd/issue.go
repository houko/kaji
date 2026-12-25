//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// issueStart is the issue a new workspace starts from and the session that works on it. The daemon briefs the session and names the branch and the workspace after the issue, as it does for the app.
type issueStart struct {
	ref, tracker, provider string
	number                 int
}

func (s *issueStart) bind(f *pflag.FlagSet) {
	cmdutil.NamedVar(f, &s.ref, "issue", "Start a session on this issue, in a new worktree: its number on the repository's forge, or its key with --tracker")
	cmdutil.NamedVar(f, &s.tracker, "tracker", "linear or jira: --issue is a key such as ENG-42 of the account the daemon is configured with")
	cmdutil.NamedVar(f, &s.provider, "provider", "Provider or provider/model of the session that works on --issue (e.g. claude/opus, codex)")
}

func (s *issueStart) check() error {
	switch {
	case s.ref == "" && (s.tracker != "" || s.provider != ""):
		return errors.New("--tracker and --provider go with --issue; use kaji run" + cmdutil.OnArg() + " to start a session on something else")
	case s.ref == "":
		return nil
	case s.provider == "":
		return errors.New("--issue needs --provider, which agent works on it (see kaji provider ls" + cmdutil.OnArg() + ")")
	}
	switch s.tracker {
	case "":
		n, err := strconv.Atoi(strings.TrimPrefix(s.ref, "#"))
		if err != nil || n <= 0 {
			return fmt.Errorf("--issue must be the number of an issue, or a key with --tracker linear or jira, not %q", s.ref)
		}
		s.number = n
	case "linear", "jira":
	default:
		return fmt.Errorf("--tracker must be linear or jira, not %q", s.tracker)
	}
	return nil
}

// apply reads the issue and adds it to req together with its session, both checked before anything is created.
func (s *issueStart) apply(ctx context.Context, cl *client.Client, req *protocol.CreateWorkspaceRequest) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	dir := req.Cwd
	if dir == "" {
		proj, err := findProject(ctx, cl, req.ProjectID)
		if err != nil {
			return err
		}
		dir = proj.Path
	}
	id, model := cmdutil.SplitProviderModel(s.provider)
	p, err := cmdutil.FindProvider(ctx, cl, id)
	if err != nil {
		return err
	}
	if err := cmdutil.CheckProviderReady(p); err != nil {
		return err
	}
	if _, err := cmdutil.CheckProviderChoice(ctx, cl, p, cmdutil.ProviderChoice{Model: model, Dir: dir}); err != nil {
		return err
	}
	req.InitialSession = &protocol.SessionConfig{Provider: p.Provider, Model: model, Mode: "default"}
	if s.tracker != "" {
		req.Issue, err = s.trackerIssue(ctx, cl)
		return err
	}
	it, err := cl.GetForgeItem(ctx, dir, protocol.ForgeItemIssue, s.number)
	if err != nil {
		return err
	}
	req.Issue = &protocol.ForgeIssue{Provider: it.Forge, Number: it.Number, Title: it.Title, Body: it.Body, State: it.State, URL: it.URL, Labels: it.Labels}
	return nil
}

// trackerLimit is how many issues a tracker lists at most.
const trackerLimit = 100

// trackerIssue finds the issue in the list the app offers it from, the only one the daemon has.
func (s *issueStart) trackerIssue(ctx context.Context, cl *client.Client) (*protocol.ForgeIssue, error) {
	list := cl.ListLinearIssues
	if s.tracker == "jira" {
		list = cl.ListJiraIssues
	}
	issues, err := list(ctx, "all", trackerLimit)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(issues, func(is protocol.ForgeIssue) bool { return strings.EqualFold(is.Identifier, s.ref) })
	if i < 0 {
		return nil, fmt.Errorf("issue %s is not among the %d issues of %s that changed last", s.ref, trackerLimit, s.tracker)
	}
	return &issues[i], nil
}

// report says which session took the issue, beside the workspace the command prints.
func (s *issueStart) report(resp protocol.CreateWorkspaceResponse) error {
	if s.ref == "" {
		return nil
	}
	if resp.Session == nil {
		return fmt.Errorf("workspace %s was created, but the session for issue %s could not be started; try kaji run --workspace %s", resp.Workspace.ID, s.ref, resp.Workspace.ID+cmdutil.OnArg())
	}
	fmt.Fprintf(os.Stderr, "Started session %s on issue %s\n", resp.Session.ID, s.ref)
	return nil
}
