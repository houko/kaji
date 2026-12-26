//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// issueStart is the issue a new workspace starts from and the session that works on it. The daemon briefs the session and names the branch and the workspace after the issue, as it does for the app.
type issueStart struct {
	issue    cmdutil.IssueRef
	provider string
}

func (s *issueStart) bind(f *pflag.FlagSet) {
	cmdutil.NamedVar(f, &s.issue.Ref, "issue", "Start a session on this issue, in a new worktree: its number on the repository's forge, or its key with --tracker")
	cmdutil.NamedVar(f, &s.issue.Tracker, "tracker", "linear or jira: --issue is a key such as ENG-42 of the account the daemon is configured with")
	cmdutil.NamedVar(f, &s.provider, "provider", "Provider or provider/model of the session that works on --issue (e.g. claude/opus, codex)")
}

func (s *issueStart) check() error {
	switch {
	case s.issue.Ref == "" && (s.issue.Tracker != "" || s.provider != ""):
		return errors.New("--tracker and --provider go with --issue; use kaji run" + cmdutil.OnArg() + " to start a session on something else")
	case s.issue.Ref == "":
		return nil
	case s.provider == "":
		return errors.New("--issue needs --provider, which agent works on it (see kaji provider ls" + cmdutil.OnArg() + ")")
	}
	return s.issue.Check()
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
	req.Issue, err = s.issue.Read(ctx, cl, dir)
	return err
}

// report says which session took the issue, beside the workspace the command prints.
func (s *issueStart) report(resp protocol.CreateWorkspaceResponse) error {
	if s.issue.Ref == "" {
		return nil
	}
	if resp.Session == nil {
		return fmt.Errorf("workspace %s was created, but the session for issue %s could not be started; try kaji run --workspace %s", resp.Workspace.ID, s.issue.Ref, resp.Workspace.ID+cmdutil.OnArg())
	}
	fmt.Fprintf(os.Stderr, "Started session %s on issue %s\n", resp.Session.ID, s.issue.Ref)
	return nil
}
