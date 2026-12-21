//go:build !js

package bots

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func studioCheckRequired(m *protocol.StudioMission) bool {
	return m.ProjectID != "" && m.Provider != "demo" && (m.Delivery || m.Room == "engineering" || m.Room == "launch")
}

func validateCheck(m *protocol.StudioMission) error {
	if len(m.Check) > 4096 || strings.ContainsRune(m.Check, 0) {
		return errors.New("invalid project check command")
	}
	if studioCheckRequired(m) && strings.TrimSpace(m.Check) == "" {
		return errors.New("specify the project check command before dispatch")
	}
	if m.Check != "" && (m.ProjectID == "" || m.Provider == "demo") {
		return errors.New("checks require a project and a non-demo provider")
	}
	return nil
}

// Signals are an owner-supplied read-only command, such as an issue or crash export, that feeds observed project data into planning.
func validateSignals(m *protocol.StudioMission) error {
	if len(m.Signals) > 4096 || strings.ContainsRune(m.Signals, 0) {
		return errors.New("invalid project signals command")
	}
	if m.Signals != "" && (m.ProjectID == "" || m.Provider == "demo") {
		return errors.New("project signals require a project and a non-demo provider")
	}
	return nil
}

// collectSignals runs the owner's signals command in the checkout. A failing source is reported to the team instead of blocking the cycle; a command that edits the checkout is refused.
func (r *studioRun) collectSignals() error {
	m := r.item.Studio
	report, err := r.s.runSignals(r.ctx, r.ws, m.Signals, m.BaseTree != "")
	if err != nil {
		return err
	}
	if err := r.available(); err != nil {
		return err
	}
	m.SignalReport = report
	return r.save()
}

// runSignals produces the report the team and the watcher compare. A failing source becomes a report; only a command that edits the checkout is an error.
func (s *Service) runSignals(parent context.Context, ws protocol.Workspace, command string, guard bool) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	before := ""
	if guard {
		tree, err := git.SnapshotTree(ctx, ws.Cwd)
		if err != nil {
			return "", err
		}
		before = tree
	}
	out, _, err := s.runInWorkspace(ctx, ws, command)
	if parent.Err() != nil {
		return "", parent.Err()
	}
	if before != "" {
		after, e := git.SnapshotTree(parent, ws.Cwd)
		if e != nil {
			return "", e
		}
		if after != before {
			return "", errors.New("the project signals command changed the checkout")
		}
	}
	switch {
	case ctx.Err() != nil:
		out = "Signals unavailable: the command timed out."
	case err != nil:
		out = "Signals unavailable: the command failed. Partial output:\n" + out
	case out == "":
		out = "Signals command returned no data."
	}
	return clipOutput(out), nil
}

// runInWorkspace runs one owner-supplied command with the workspace environment and returns its redacted output.
func (s *Service) runInWorkspace(ctx context.Context, ws protocol.Workspace, command string) (string, *int, error) {
	opts := worktree.RunOptions{Commands: []string{command}, Cwd: ws.Cwd}
	if env := s.deps.WorkspaceEnv; env != nil {
		opts.Env = env(ws.ID, ws.Cwd)
	}
	results, err := worktree.Run(ctx, opts)
	if len(results) == 0 {
		return "", nil, err
	}
	out := strings.TrimSpace(results[0].Output)
	if redact := s.deps.RedactOutput; redact != nil {
		out = redact(ws.ID, out)
	}
	return out, results[0].ExitCode, err
}

// clipOutput keeps the last 4096 runes, where failures usually are.
func clipOutput(out string) string {
	if n := utf8.RuneCountInString(out); n > 4096 {
		out = "…" + string([]rune(out)[n-4096:])
	}
	return strings.ToValidUTF8(out, string(utf8.RuneError))
}

// Preserve the outcome when the current evidence is replaced by a repair or an owner recheck.
func archiveStudioCheck(m *protocol.StudioMission) {
	if e := m.Evidence; m.ManagerID != "" && e != nil && e.ExitCode != nil {
		m.PastChecks = append(m.PastChecks, protocol.StudioCheckResult{FinishedAt: e.FinishedAt, Passed: e.Passed()})
	}
	m.Evidence = nil
}

// Check results come from the daemon. A model's report cannot certify a build.
func (r *studioRun) verify() error {
	m := r.item.Studio
	m.Decision, m.DecisionReason, m.ManagerEscalated = "", "", false
	if m.BaseTree != "" || m.Check != "" {
		archiveStudioCheck(m)
		m.Phase, m.ActiveID = "checking", ""
		if err := r.save(); err != nil {
			return err
		}
		e := r.checkWorkspace()
		if err := r.available(); err != nil {
			return err
		}
		m.Evidence = &e
		if m.Stage == protocol.StudioReleaseStage && m.QualityCheck != "" && m.PanelApproved() {
			test, err := r.checkReleaseArchive()
			if err != nil {
				e.Failure = clipOutput("ZIP playtest: " + err.Error())
			} else {
				e.ReleaseTest = test
			}
		}
		if m.Strategy != nil && m.StrategyTree != "" && m.StrategyTree != e.Tree {
			m.Strategy = nil
		}
	}
	if m.QualityCheck != "" && m.Stage == protocol.StudioEngineeringStage && m.Evidence.Passed() && !m.OwnerReview {
		return r.reviewQuality()
	}
	if m.ManagerID != "" && !m.OwnerReview {
		return r.manageReview()
	}
	m.Phase, m.ActiveID = "review", ""
	r.item.Status = protocol.BotItemNeedsYou
	return r.save()
}

func (r *studioRun) checkWorkspace() (e protocol.StudioEvidence) {
	m := r.item.Studio
	start := time.Now()
	defer func() { e.FinishedAt = time.Now().UTC(); e.DurationMS = time.Since(start).Milliseconds() }()
	ctx, cancel := context.WithTimeout(r.ctx, m.CheckLimit())
	defer cancel()
	if m.BaseTree != "" {
		tree, err := git.SnapshotTree(ctx, r.ws.Cwd)
		if err != nil {
			e.Failure = err.Error()
			return
		}
		e.Tree = tree
		if r.item.ID != "" {
			e.Checkpoint, err = git.PinTree(ctx, r.ws.Cwd, "refs/kaji/studio/"+r.item.ID+"/versions/"+tree, tree)
			if err != nil {
				e.Failure = err.Error()
				return
			}
		}
		paths, err := git.TurnDiffNames(ctx, r.ws.Cwd, m.BaseTree, tree)
		if err != nil {
			e.Failure = err.Error()
			return
		}
		e.Paths = paths[:min(120, len(paths))]
		e.Diff, err = git.TurnDiffStat(ctx, r.ws.Cwd, m.BaseTree, tree)
		if err != nil {
			e.Failure = err.Error()
			return
		}
		if (m.Delivery || m.Room == "engineering") && e.Diff.Files == 0 && m.Provider != "demo" {
			e.Failure = "no changes since the assignment started"
			return
		}
	}
	if m.Check == "" {
		return
	}
	opts := worktree.RunOptions{Commands: []string{m.Check}, Cwd: r.ws.Cwd}
	if env := r.s.deps.WorkspaceEnv; env != nil {
		opts.Env = env(r.ws.ID, r.ws.Cwd)
	}
	results, err := worktree.Run(ctx, opts)
	if len(results) > 0 {
		res := results[0]
		e.ExitCode = res.ExitCode
		out := strings.TrimSpace(res.Output)
		if redact := r.s.deps.RedactOutput; redact != nil {
			out = redact(r.ws.ID, out)
		}
		if len(out) > 4096 {
			out = "…" + out[len(out)-4096:]
		}
		e.Output = strings.ToValidUTF8(out, string(utf8.RuneError))
	}
	if ctx.Err() != nil {
		e.Failure = ctx.Err().Error()
		return
	}
	if err != nil {
		e.Failure = "could not execute project check"
		if e.ExitCode != nil {
			e.Failure = fmt.Sprintf("project check exited with %d", *e.ExitCode)
		}
		return
	}
	if m.BaseTree != "" {
		after, err := git.SnapshotTree(ctx, r.ws.Cwd)
		if err != nil {
			e.Failure = err.Error()
		} else if after != e.Tree {
			e.Failure = "files changed during verification"
		}
	}
	return
}

func (s *Service) validateDelivery(it protocol.BotItem) error {
	m := it.Studio
	if m.Phase != "review" || it.Status != protocol.BotItemNeedsYou {
		return errors.New("delivery is not awaiting review")
	}
	if !m.QualityApproved() {
		return errors.New("quality review has not approved this version")
	}
	if m.Check == "" && m.BaseTree == "" {
		return nil
	}
	if m.Evidence == nil || m.Evidence.Failure != "" || (m.Check != "" && !m.Evidence.Passed()) {
		return errors.New("project checks have not passed")
	}
	return s.validateStudioTree(it)
}

func (s *Service) validateStudioTree(it protocol.BotItem) error {
	m := it.Studio
	if m.BaseTree == "" {
		return nil
	}
	ws, ok, err := s.deps.Store.GetWorkspace(it.WorkspaceID)
	if err != nil {
		return err
	}
	if !ok || ws.Archived || ws.ProjectID != m.ProjectID {
		return errors.New("project workspace unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now, err := git.SnapshotTree(ctx, ws.Cwd)
	if err != nil {
		return err
	}
	if now != m.Evidence.Tree {
		return errors.New("the workspace changed after review; run checks again")
	}
	return nil
}
