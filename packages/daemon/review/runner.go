//go:build !js

package review

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// reviewPromptName is the saved prompt a reviewer's instructions are rendered from, so a repository or this host can reword it.
const reviewPromptName = "review"

// listLimit caps the runs a workspace lists.
const listLimit = 50

// Host is what the runner needs from the daemon: the durable review notes, which it validates, stores and pushes to clients, the modes a provider offers, and pushing a changed run.
type Host interface {
	// ListReviewNotes returns a workspace's notes placed where their lines now are.
	ListReviewNotes(workspaceID string) ([]protocol.ReviewNote, error)
	// SaveSessionReviewNotes stores notes a reviewer wrote, keeping their authorship, and pushes the workspace's notes.
	SaveSessionReviewNotes(workspaceID string, notes []protocol.ReviewNote) error
	// MarkReviewNotesSent records that notes went to a session now and pushes the workspace's notes.
	MarkReviewNotesSent(workspaceID string, ids []string) error
	// ProviderModes lists the session modes provider offers.
	ProviderModes(ctx context.Context, provider string) []protocol.SessionMode
	// ReviewUpdated pushes a changed run to every client.
	ReviewUpdated(run protocol.ReviewRun)
}

// Runner starts review sessions and follows them to their verdict.
type Runner struct {
	// mu serializes run changes, so a reviewer's turn end cannot race the request that started it.
	mu       sync.Mutex
	store    *store.Store
	sessions *session.Manager
	git      *git.Service
	prompts  *prompts.Library
	config   func() protocol.DaemonConfig
	host     Host
	unsub    func()
}

// NewRunner builds the runner over the daemon's store, sessions, git service and saved prompts; config supplies the daemon's review settings.
func NewRunner(st *store.Store, am *session.Manager, gitSvc *git.Service, lib *prompts.Library, config func() protocol.DaemonConfig, host Host) *Runner {
	return &Runner{store: st, sessions: am, git: gitSvc, prompts: lib, config: config, host: host}
}

// Start follows reviewer and reviewed sessions' turns and settles the runs a restart left behind: a running run whose reviewer no longer works ends, and findings waiting for an idle session go out.
func (r *Runner) Start() {
	r.unsub = r.sessions.Subscribe("review-runner", session.Listener{
		OnTurnSettled: r.turnSettled,
		OnDeleted:     r.sessionDeleted,
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	running, err := r.store.ListRunningReviewRuns()
	if err != nil {
		log.Printf("review: list running runs: %v", err)
	}
	for _, run := range running {
		reviewer, ok := r.sessions.Get(run.ReviewerSessionID)
		if !ok || !sessionBusy(reviewer) {
			r.completeLocked(run)
		}
	}
	pending, err := r.store.ListPendingReviewSends()
	if err != nil {
		log.Printf("review: list pending sends: %v", err)
	}
	for _, run := range pending {
		r.trySendLocked(run)
	}
}

// Close stops following sessions.
func (r *Runner) Close() {
	if r.unsub != nil {
		r.unsub()
	}
}

func sessionBusy(a protocol.SessionSnapshot) bool {
	return a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || len(a.QueuedMessages) > 0
}

// Checks lists the checks a workspace's reviews can apply; repoErr describes repository checks that were left out.
func (r *Runner) Checks(workspaceID string) (checks []protocol.ReviewCheck, repoErr error, err error) {
	ws, ok, err := r.store.GetWorkspace(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, fmt.Errorf("workspace %q not found", workspaceID)
	}
	cfg, cfgErr := LoadRepoConfig(ws.Cwd)
	checks, repoErr = LoadChecks(ws.Cwd, cfg)
	return checks, errors.Join(cfgErr, repoErr), nil
}

// List returns a workspace's runs, newest first.
func (r *Runner) List(workspaceID string) ([]protocol.ReviewRun, error) {
	runs, err := r.store.ListReviewRuns(workspaceID, listLimit)
	if runs == nil {
		runs = []protocol.ReviewRun{}
	}
	return runs, err
}

// RequestOptions qualify a review request for its caller: ClampMode caps the mode of the reviewer session it starts (nil keeps it), as an outside MCP client's mode ceiling does.
type RequestOptions struct {
	ClampMode func(mode string) (string, error)
}

// Request starts a review of req.SessionID's changes, or attaches the request to the review of that session still running, which then also covers its scope, checks and focus. The reviewed session is never interrupted.
func (r *Runner) Request(ctx context.Context, req protocol.ReviewRunRequest, opts RequestOptions) (protocol.ReviewRunResponse, error) {
	// The reviewer reports only through add_review_note and finish_review, which are orchestration tools.
	if !r.config().KajiToolGroupEnabled(protocol.KajiToolGroupOrchestration) {
		return protocol.ReviewRunResponse{}, errors.New("the review session needs Kaji's orchestration tools, which are turned off in this daemon's settings")
	}
	target, ok := r.sessions.Get(strings.TrimSpace(req.SessionID))
	if !ok {
		return protocol.ReviewRunResponse{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	switch {
	case target.Archived:
		return protocol.ReviewRunResponse{}, errors.New("session is archived")
	case protocol.IsReviewSession(target):
		return protocol.ReviewRunResponse{}, errors.New("a reviewer's own work cannot be reviewed")
	case req.WorkspaceID != "" && req.WorkspaceID != target.WorkspaceID:
		return protocol.ReviewRunResponse{}, errors.New("session is not in that workspace")
	}
	scope, err := req.Scope.Normalize()
	if err != nil {
		return protocol.ReviewRunResponse{}, err
	}
	ws, ok, err := r.store.GetWorkspace(target.WorkspaceID)
	if err != nil {
		return protocol.ReviewRunResponse{}, err
	}
	if !ok {
		return protocol.ReviewRunResponse{}, errors.New("session has no workspace")
	}
	cwd := target.Cwd
	if cwd == "" {
		cwd = ws.Cwd
	}
	diffOpts, err := r.diffOptions(ws, target.ID, scope)
	if err != nil {
		return protocol.ReviewRunResponse{}, err
	}
	statOpts := diffOpts
	statOpts.StatOnly = true
	diff, err := r.git.DiffWithOptions(ctx, cwd, statOpts)
	if err != nil {
		return protocol.ReviewRunResponse{}, err
	}
	paths := make([]string, len(diff.Files))
	for i, f := range diff.Files {
		paths[i] = f.Path
	}
	repoCfg, cfgErr := LoadRepoConfig(cwd)
	if cfgErr != nil {
		return protocol.ReviewRunResponse{}, cfgErr
	}
	all, repoErr := LoadChecks(cwd, repoCfg)
	if repoErr != nil {
		log.Printf("review: checks of %s: %v", cwd, repoErr)
	}
	checks, err := Select(all, req.Checks, paths)
	if err != nil {
		return protocol.ReviewRunResponse{}, err
	}
	focus := strings.TrimSpace(req.Focus)

	r.mu.Lock()
	defer r.mu.Unlock()
	if active, ok := r.activeRunLocked(target.ID); ok {
		run, err := r.attachLocked(active, scope, checks, focus)
		return protocol.ReviewRunResponse{Run: run, Attached: true}, err
	}
	run := protocol.ReviewRun{
		ID:                "rv-" + uuid.NewString()[:8],
		WorkspaceID:       target.WorkspaceID,
		SessionID:         target.ID,
		ReviewerSessionID: "se-" + uuid.NewString()[:8],
		Scope:             scope,
		Focus:             focus,
		Requests:          1,
		Status:            protocol.ReviewStatusRunning,
		AutoSend:          r.config().Review.AutoSend,
	}
	if repoCfg.AutoSend != nil {
		run.AutoSend = *repoCfg.AutoSend
	}
	for _, c := range checks {
		run.Checks = append(run.Checks, c.Name)
	}
	profile := r.reviewerProfile(target, repoCfg.Profile, checks)
	readOnly := false
	if profile.Mode == "" {
		profile.Mode, readOnly = r.readOnlyMode(ctx, profile.Provider)
	}
	if opts.ClampMode != nil {
		clamped, err := opts.ClampMode(profile.Mode)
		if err != nil {
			return protocol.ReviewRunResponse{}, err
		}
		readOnly = readOnly && clamped == profile.Mode
		profile.Mode = clamped
	}
	rendered, err := r.renderReviewPrompt(ctx, ws, cwd, diff.Files, focus)
	if err != nil {
		return protocol.ReviewRunResponse{}, err
	}
	text := reviewerPrompt(reviewerPromptInput{
		run:      run,
		target:   target,
		scope:    r.describeScope(ctx, ws, cwd, diffOpts, scope),
		rendered: rendered,
		checks:   checks,
		readOnly: readOnly,
	})
	r.supersedeLocked(target)
	saved, err := r.store.SaveReviewRun(run)
	if err != nil {
		return protocol.ReviewRunResponse{}, err
	}
	thinking := ""
	if profile.Provider == target.Provider && profile.Model == target.Model {
		thinking = target.ThinkingOption
	}
	if _, err := r.sessions.Create(protocol.CreateSessionRequest{
		SessionID:   run.ReviewerSessionID,
		WorkspaceID: target.WorkspaceID,
		Cwd:         cwd,
		Config: protocol.SessionConfig{
			Provider:        profile.Provider,
			Model:           profile.Model,
			Mode:            profile.Mode,
			ThinkingOption:  thinking,
			Title:           reviewerTitle(target),
			TitleSource:     protocol.TitleSourceAuto,
			ParentSessionID: target.ID,
			Labels:          map[string]string{protocol.ReviewSessionLabel: "1"},
			InjectKajiTools: true,
		},
		Prompt: text,
	}); err != nil {
		// A reviewer that never started leaves a run that cannot finish, so it ends at once.
		saved.Status, saved.FinishedAt = protocol.ReviewStatusStopped, time.Now().UTC()
		if s, serr := r.store.SaveReviewRun(saved); serr == nil {
			r.host.ReviewUpdated(s)
		}
		if _, ok := r.sessions.Get(run.ReviewerSessionID); ok {
			// Deleting reports to sessionDeleted, which takes r.mu, so it runs once this request lets go of it.
			go func(id string) {
				if derr := r.sessions.Delete(id); derr != nil {
					log.Printf("review: delete reviewer %s: %v", id, derr)
				}
			}(run.ReviewerSessionID)
		}
		return protocol.ReviewRunResponse{}, err
	}
	r.host.ReviewUpdated(saved)
	return protocol.ReviewRunResponse{Run: saved}, nil
}

// reviewerTitle names a reviewer after the session it reviews.
func reviewerTitle(target protocol.SessionSnapshot) string {
	if t := strings.TrimSpace(target.Title); t != "" {
		return "Review: " + t
	}
	return "Review"
}

// activeRunLocked finds the running review of sessionID.
func (r *Runner) activeRunLocked(sessionID string) (protocol.ReviewRun, bool) {
	running, err := r.store.ListRunningReviewRuns()
	if err != nil {
		return protocol.ReviewRun{}, false
	}
	for _, run := range running {
		if run.SessionID == sessionID {
			return run, true
		}
	}
	return protocol.ReviewRun{}, false
}

// supersedeLocked acknowledges the finished reviews of target the user has not dismissed yet: a new review replaces their cards, and their notes stay in the diff.
func (r *Runner) supersedeLocked(target protocol.SessionSnapshot) {
	runs, err := r.store.ListReviewRuns(target.WorkspaceID, listLimit)
	if err != nil {
		return
	}
	for _, run := range runs {
		if run.SessionID == target.ID && run.Finished() && !run.Acknowledged {
			r.acknowledgeLocked(run)
		}
	}
}

// attachLocked adds a request to a running review: the reviewer gets the new scope, checks and focus as a queued message, and the run waits for a new verdict.
func (r *Runner) attachLocked(run protocol.ReviewRun, scope protocol.ReviewScope, checks []protocol.ReviewCheck, focus string) (protocol.ReviewRun, error) {
	var added []protocol.ReviewCheck
	for _, c := range checks {
		if !slices.Contains(run.Checks, c.Name) {
			run.Checks = append(run.Checks, c.Name)
			added = append(added, c)
		}
	}
	if focus != "" {
		if run.Focus != "" {
			run.Focus += "; "
		}
		run.Focus += focus
	}
	run.Requests++
	run.Verdict, run.Summary = "", ""
	if _, err := r.sessions.SendMessage(protocol.SendSessionMessageRequest{
		SessionID:          run.ReviewerSessionID,
		Text:               attachedRequestPrompt(run, scope, added, focus),
		ActiveTurnBehavior: protocol.ActiveTurnQueue,
	}); err != nil {
		return run, err
	}
	saved, err := r.store.SaveReviewRun(run)
	if err != nil {
		return run, err
	}
	r.host.ReviewUpdated(saved)
	return saved, nil
}

// reviewerProfile picks the reviewer's provider, model and mode: the repository's review profile, else the provider the applied checks agree on, else the daemon's profile, else the reviewed session's own provider and model. A level that names a provider brings its own model and mode, which belong to that provider.
func (r *Runner) reviewerProfile(target protocol.SessionSnapshot, repo protocol.ReviewProfile, checks []protocol.ReviewCheck) protocol.ReviewProfile {
	daemon := r.config().Review.Profile
	for _, p := range []protocol.ReviewProfile{repo, checksProfile(checks), daemon} {
		if p.Provider != "" {
			return p
		}
	}
	mode := repo.Mode
	if mode == "" {
		mode = daemon.Mode
	}
	return protocol.ReviewProfile{Provider: target.Provider, Model: target.Model, Mode: mode}
}

// checksProfile is the provider and model every applied check that names a provider agrees on; checks that disagree give none.
func checksProfile(checks []protocol.ReviewCheck) protocol.ReviewProfile {
	var p protocol.ReviewProfile
	for _, c := range checks {
		if c.Provider == "" {
			continue
		}
		if p.Provider != "" && (p.Provider != c.Provider || p.Model != c.Model) {
			return protocol.ReviewProfile{}
		}
		p.Provider, p.Model = c.Provider, c.Model
	}
	return p
}

// readOnlyModes are the mode IDs of a provider's read-only or planning mode, as acpModeAlias maps Kaji's plan mode.
var readOnlyModes = []string{"plan", "read-only", "readonly"}

// readOnlyMode returns the provider's read-only mode and true, or the default mode and false when it has none; the reviewer is then told not to edit files.
func (r *Runner) readOnlyMode(ctx context.Context, provider string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	modes := r.host.ProviderModes(ctx, provider)
	for _, want := range readOnlyModes {
		for _, m := range modes {
			if strings.EqualFold(m.ID, want) {
				return m.ID, true
			}
		}
	}
	return "default", false
}

// diffOptions selects the diff of a scope: the working tree's uncommitted changes, everything since the merge base with the workspace's base branch, or one turn of sessionID between its checkpoints.
func (r *Runner) diffOptions(ws protocol.Workspace, sessionID string, scope protocol.ReviewScope) (git.DiffOptions, error) {
	if turnID, ok := scope.TurnID(); ok {
		rows, err := r.store.ListTimelinePrompts(sessionID)
		if err != nil {
			return git.DiffOptions{}, err
		}
		for _, row := range rows {
			if row.Item.TurnID == turnID && row.Item.CheckpointRef != "" {
				return git.DiffOptions{Mode: protocol.DiffModeTurn, FromRef: row.Item.CheckpointRef, ToRef: row.Item.EndCheckpointRef}, nil
			}
		}
		return git.DiffOptions{}, fmt.Errorf("turn %q of session %s has no checkpoint to review", turnID, sessionID)
	}
	if scope == protocol.ReviewScopeWorkingTree {
		return git.DiffOptions{Mode: protocol.DiffModeWorkingTree}, nil
	}
	return git.DiffOptions{Mode: protocol.DiffModeAll, BaseRef: ws.BaseBranch}, nil
}

// describeScope tells the reviewer which changes to read and the git command that shows them.
func (r *Runner) describeScope(ctx context.Context, ws protocol.Workspace, cwd string, opts git.DiffOptions, scope protocol.ReviewScope) string {
	switch opts.Mode {
	case protocol.DiffModeTurn:
		turnID, _ := scope.TurnID()
		to := opts.ToRef
		if to == "" {
			return fmt.Sprintf("the changes turn %s made so far (git diff %s, untracked files included)", turnID, opts.FromRef)
		}
		return fmt.Sprintf("the changes turn %s made (git diff %s %s)", turnID, opts.FromRef, to)
	case protocol.DiffModeWorkingTree:
		return "the uncommitted changes of the working tree (git diff HEAD, plus untracked files)"
	}
	pc := r.git.PromptContext(ctx, cwd, ws.BaseBranch)
	if pc.MergeBase == "" {
		return "the uncommitted changes of the working tree (git diff HEAD, plus untracked files)"
	}
	return fmt.Sprintf("the changes of branch %s since it left %s (git diff %s, which includes uncommitted changes; untracked files count too)", pc.Branch, pc.Base, pc.MergeBase)
}

// renderReviewPrompt renders the review saved prompt (the repository's or this host's copy when there is one) with the focus and the scope's changed files.
func (r *Runner) renderReviewPrompt(ctx context.Context, ws protocol.Workspace, cwd string, files []protocol.CheckoutDiffFile, focus string) (string, error) {
	p, err := r.prompts.Resolve(&ws, reviewPromptName)
	if err != nil {
		return "", err
	}
	vars := r.prompts.Variables(ctx, &ws, cwd, p.Body, "")
	stats := make([]git.DiffStat, len(files))
	for i, f := range files {
		stats[i] = git.DiffStat{Path: f.Path, Additions: f.Additions, Deletions: f.Deletions}
	}
	vars[protocol.PromptVarDiffFiles] = prompts.DiffFileList(stats)
	return prompts.Render(p, map[string]string{"focus": focus}, vars)
}

// NoteInput is a finding a reviewer writes with add_review_note: Lines are 1-based on Side of the diff (new when empty), Severity defaults to the check's.
type NoteInput struct {
	// ReviewID names the run; empty means the run Caller reviews for.
	ReviewID string
	// Caller is the session calling the tool, "" for an outside client.
	Caller    string
	Path      string
	StartLine int
	EndLine   int
	Side      protocol.ReviewNoteSide
	Body      string
	Severity  string
	Check     string
}

// runFor resolves the run a reviewer tool acts on: the one named, else the one the calling session reviews for. Only that run's reviewer, or a client outside any session, may write to it.
func (r *Runner) runFor(reviewID, caller string) (protocol.ReviewRun, error) {
	var (
		run protocol.ReviewRun
		ok  bool
		err error
	)
	switch {
	case reviewID != "":
		run, ok, err = r.store.GetReviewRun(reviewID)
	case caller != "":
		run, ok, err = r.store.ReviewRunByReviewer(caller)
	default:
		return run, errors.New("reviewId is required outside a reviewer session")
	}
	if err != nil {
		return run, err
	}
	if !ok {
		return run, errors.New("no such review; only a reviewer session started by a review can write findings")
	}
	if caller != "" && run.ReviewerSessionID != caller {
		return run, errors.New("only the review's reviewer session can write to it")
	}
	if run.Acknowledged {
		return run, errors.New("the review was already closed")
	}
	return run, nil
}

// AddNote writes a reviewer's finding as a durable review note on the reviewed session's diff, anchored to the text of its lines.
func (r *Runner) AddNote(ctx context.Context, in NoteInput) (protocol.ReviewNote, protocol.ReviewRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, err := r.runFor(in.ReviewID, in.Caller)
	if err != nil {
		return protocol.ReviewNote{}, run, err
	}
	file, err := cleanRelPath(in.Path)
	if err != nil {
		return protocol.ReviewNote{}, run, err
	}
	body := strings.TrimSpace(in.Body)
	if body == "" {
		return protocol.ReviewNote{}, run, errors.New("body is required")
	}
	if n := utf8.RuneCountInString(body); n > protocol.ReviewNoteBodyMaxChars {
		return protocol.ReviewNote{}, run, fmt.Errorf("body has %d characters, more than %d", n, protocol.ReviewNoteBodyMaxChars)
	}
	start, end := in.StartLine, in.EndLine
	if end == 0 {
		end = start
	}
	if start < 1 || end < start {
		return protocol.ReviewNote{}, run, errors.New("startLine and endLine are 1-based line numbers with endLine >= startLine")
	}
	side := protocol.ReviewNoteSideNew
	switch in.Side {
	case "", protocol.ReviewNoteSideNew:
	case protocol.ReviewNoteSideOld:
		side = protocol.ReviewNoteSideOld
	default:
		return protocol.ReviewNote{}, run, fmt.Errorf("side must be new or old, got %q", in.Side)
	}
	ws, ok, err := r.store.GetWorkspace(run.WorkspaceID)
	if err != nil {
		return protocol.ReviewNote{}, run, err
	}
	if !ok {
		return protocol.ReviewNote{}, run, errors.New("workspace not found")
	}
	cwd := ws.Cwd
	if reviewed, ok := r.sessions.Get(run.SessionID); ok && reviewed.Cwd != "" {
		cwd = reviewed.Cwd
	}
	check := strings.TrimSpace(in.Check)
	severity := protocol.ReviewSeverity(strings.TrimSpace(in.Severity))
	if severity == "" {
		severity = r.checkSeverity(cwd, check)
	} else if severity, err = protocol.ParseReviewSeverity(string(severity)); err != nil {
		return protocol.ReviewNote{}, run, err
	}
	content, err := r.sideContent(ctx, ws, run, cwd, file, side)
	if err != nil {
		// The reviewer works in the workspace folder, so it may have named the file from there. Notes name it from the repository root.
		if dir := r.git.DirInRepo(ctx, cwd); dir != "" {
			if text, derr := r.sideContent(ctx, ws, run, cwd, path.Join(dir, file), side); derr == nil {
				file, content, err = path.Join(dir, file), text, nil
			}
		}
	}
	if err != nil {
		return protocol.ReviewNote{}, run, err
	}
	if lines := strings.Count(content, "\n") + 1; end > lines {
		return protocol.ReviewNote{}, run, fmt.Errorf("%s has %d lines on the %s side, so lines %d-%d are not in it", file, lines, side, start, end)
	}
	note := protocol.ReviewNote{
		ID:              "rn-" + uuid.NewString()[:12],
		WorkspaceID:     run.WorkspaceID,
		File:            file,
		StartLine:       start - 1,
		EndLine:         end - 1,
		Side:            side,
		Body:            body,
		AnchorText:      protocol.ReviewNoteAnchor(content, start-1, end-1),
		ReviewID:        run.ID,
		AuthorSessionID: run.ReviewerSessionID,
		SessionID:       run.SessionID,
		Severity:        severity,
		Check:           check,
	}
	if err := r.host.SaveSessionReviewNotes(run.WorkspaceID, []protocol.ReviewNote{note}); err != nil {
		return protocol.ReviewNote{}, run, err
	}
	run.Findings.Add(severity)
	saved, err := r.store.SaveReviewRun(run)
	if err != nil {
		return note, run, err
	}
	r.host.ReviewUpdated(saved)
	return note, saved, nil
}

// checkSeverity is the severity of the check named name, warning when there is no such check.
func (r *Runner) checkSeverity(cwd, name string) protocol.ReviewSeverity {
	if name != "" {
		cfg, _ := LoadRepoConfig(cwd)
		checks, _ := LoadChecks(cwd, cfg)
		for _, c := range checks {
			if c.Name == name {
				return c.Severity
			}
		}
	}
	return protocol.ReviewSeverityWarning
}

// sideContent is the text of one side of file, which is named from the repository root, in the run's diff; a file the diff does not change has its working tree text on either side.
func (r *Runner) sideContent(ctx context.Context, ws protocol.Workspace, run protocol.ReviewRun, cwd, file string, side protocol.ReviewNoteSide) (string, error) {
	opts, err := r.diffOptions(ws, run.SessionID, run.Scope)
	if err == nil {
		opts.Paths, opts.LoadGenerated = []string{file}, true
		if diff, derr := r.git.DiffWithOptions(ctx, cwd, opts); derr == nil {
			for _, f := range diff.Files {
				if f.Path != file {
					continue
				}
				if f.Binary {
					return "", fmt.Errorf("%s is a binary file", file)
				}
				content, blob := f.NewContent, f.NewBlob
				if side == protocol.ReviewNoteSideOld {
					content, blob = f.OldContent, f.OldBlob
				}
				if !f.TooLarge || blob == "" {
					return content, nil
				}
				// A file too large for the diff is read whole from git, or below from the working tree when git has not stored it.
				if text, terr := r.git.BlobText(ctx, cwd, blob); terr == nil {
					return text, nil
				}
			}
		}
	}
	if root, err := r.git.RepoRoot(ctx, cwd); err == nil {
		cwd = root
	}
	b, err := store.ReadFile(filepath.Join(cwd, filepath.FromSlash(file)))
	if err != nil {
		return "", fmt.Errorf("%s is not in the reviewed changes or the working tree", file)
	}
	return string(b), nil
}

// cleanRelPath accepts a slash-separated path inside the checkout.
func cleanRelPath(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	clean := path.Clean(strings.TrimPrefix(p, "./"))
	if p == "" || path.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || filepath.IsAbs(p) {
		return "", fmt.Errorf("path must be relative to the repository root, got %q", p)
	}
	return clean, nil
}

// Finish records a reviewer's verdict and summary. The run is done when the reviewer's turn ends, or at once when it is not working.
func (r *Runner) Finish(reviewID, caller, summary string, verdict protocol.ReviewVerdict) (protocol.ReviewRun, error) {
	switch verdict {
	case protocol.ReviewVerdictPass, protocol.ReviewVerdictChangesRequested:
	default:
		return protocol.ReviewRun{}, fmt.Errorf("verdict must be pass or changes_requested, got %q", verdict)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	run, err := r.runFor(reviewID, caller)
	if err != nil {
		return run, err
	}
	run.Verdict, run.Summary = verdict, strings.TrimSpace(summary)
	// A run that already ended without a verdict (its reviewer stopped, or the daemon restarted under it) is done once the reviewer gives one, as no later turn end completes it.
	if reviewer, ok := r.sessions.Get(run.ReviewerSessionID); !ok || !sessionBusy(reviewer) || run.Finished() {
		return r.completeLocked(run), nil
	}
	saved, err := r.store.SaveReviewRun(run)
	if err != nil {
		return run, err
	}
	r.host.ReviewUpdated(saved)
	return saved, nil
}

// completeLocked ends a run once its reviewer stopped working: done with a verdict, stopped without one. A done run with findings and auto send sends them once the reviewed session is idle.
func (r *Runner) completeLocked(run protocol.ReviewRun) protocol.ReviewRun {
	run.Status = protocol.ReviewStatusStopped
	if run.Verdict != "" {
		run.Status = protocol.ReviewStatusDone
	}
	run.FinishedAt = time.Now().UTC()
	run.SendPending = run.Status == protocol.ReviewStatusDone && run.AutoSend && run.Findings.Total > 0 && run.SentAt.IsZero()
	saved, err := r.store.SaveReviewRun(run)
	if err != nil {
		log.Printf("review %s: save: %v", run.ID, err)
		return run
	}
	r.host.ReviewUpdated(saved)
	if saved.SendPending {
		return r.trySendLocked(saved)
	}
	return saved
}

// trySendLocked sends a run's pending findings when the reviewed session is idle; a busy session gets them when its turn ends.
func (r *Runner) trySendLocked(run protocol.ReviewRun) protocol.ReviewRun {
	target, ok := r.sessions.Get(run.SessionID)
	if ok && sessionBusy(target) {
		return run
	}
	sent, err := r.sendLocked(run)
	if err != nil {
		log.Printf("review %s: send findings: %v", run.ID, err)
		run.SendPending = false
		if saved, serr := r.store.SaveReviewRun(run); serr == nil {
			r.host.ReviewUpdated(saved)
			return saved
		}
	}
	return sent
}

// Send delivers a finished run's open findings to the reviewed session as one message from the reviewer and marks those notes sent.
func (r *Runner) Send(ctx context.Context, reviewID string) (protocol.ReviewRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok, err := r.store.GetReviewRun(reviewID)
	if err != nil {
		return run, err
	}
	if !ok {
		return run, fmt.Errorf("review %q not found", reviewID)
	}
	if !run.Finished() {
		return run, errors.New("the review is still running")
	}
	return r.sendLocked(run)
}

func (r *Runner) sendLocked(run protocol.ReviewRun) (protocol.ReviewRun, error) {
	all, err := r.host.ListReviewNotes(run.WorkspaceID)
	if err != nil {
		return run, err
	}
	var notes []protocol.ReviewNote
	var ids []string
	for _, n := range all {
		if n.ReviewID == run.ID && !n.Resolved {
			notes = append(notes, n)
			ids = append(ids, n.ID)
		}
	}
	if len(notes) == 0 {
		return run, errors.New("the review has no open findings to send")
	}
	reviewer, _ := r.sessions.Get(run.ReviewerSessionID)
	text := protocol.ReviewCommentsPrompt(findingsHeading(run, reviewer), notes, r.newContents(run, notes))
	if _, err := r.sessions.Deliver(protocol.SendSessionMessageRequest{
		SessionID:          run.SessionID,
		Text:               text,
		SourceSessionID:    run.ReviewerSessionID,
		ActiveTurnBehavior: protocol.ActiveTurnQueue,
	}); err != nil {
		return run, err
	}
	if err := r.host.MarkReviewNotesSent(run.WorkspaceID, ids); err != nil {
		log.Printf("review %s: mark notes sent: %v", run.ID, err)
	}
	run.SentAt, run.SendPending = time.Now().UTC(), false
	saved, err := r.store.SaveReviewRun(run)
	if err != nil {
		return run, err
	}
	r.host.ReviewUpdated(saved)
	return saved, nil
}

// newContents reads the new side of the files notes are on, so the findings quote their lines.
func (r *Runner) newContents(run protocol.ReviewRun, notes []protocol.ReviewNote) map[string]string {
	ws, ok, err := r.store.GetWorkspace(run.WorkspaceID)
	if err != nil || !ok {
		return nil
	}
	cwd := ws.Cwd
	if reviewed, ok := r.sessions.Get(run.SessionID); ok && reviewed.Cwd != "" {
		cwd = reviewed.Cwd
	}
	if root, err := r.git.RepoRoot(context.Background(), cwd); err == nil {
		cwd = root
	}
	out := map[string]string{}
	for _, n := range notes {
		if _, seen := out[n.File]; seen || n.OnOldSide() {
			continue
		}
		if b, err := store.ReadFile(filepath.Join(cwd, filepath.FromSlash(n.File))); err == nil && len(b) <= maxQuotedFileBytes {
			out[n.File] = string(b)
		}
	}
	return out
}

// maxQuotedFileBytes caps a file the findings quote lines from.
const maxQuotedFileBytes = 512 * 1024

// Acknowledge closes a finished run's card and archives its reviewer, which stays browsable in the archive.
func (r *Runner) Acknowledge(reviewID string) (protocol.ReviewRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok, err := r.store.GetReviewRun(reviewID)
	if err != nil {
		return run, err
	}
	if !ok {
		return run, fmt.Errorf("review %q not found", reviewID)
	}
	if !run.Finished() {
		return run, errors.New("the review is still running")
	}
	return r.acknowledgeLocked(run), nil
}

func (r *Runner) acknowledgeLocked(run protocol.ReviewRun) protocol.ReviewRun {
	if run.Acknowledged {
		return run
	}
	run.Acknowledged, run.SendPending = true, false
	saved, err := r.store.SaveReviewRun(run)
	if err != nil {
		log.Printf("review %s: save: %v", run.ID, err)
		return run
	}
	r.host.ReviewUpdated(saved)
	if reviewer, ok := r.sessions.Get(run.ReviewerSessionID); ok && !reviewer.Archived {
		if _, err := r.sessions.Archive(reviewer.ID, true); err != nil {
			log.Printf("review %s: archive reviewer: %v", run.ID, err)
		}
	}
	return saved
}

// turnSettled ends the run of a reviewer whose work is done, and sends pending findings to a reviewed session that just became idle.
func (r *Runner) turnSettled(ev session.TurnSettled) {
	if ev.Continues {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if protocol.IsReviewSession(ev.Session) {
		// A request that joined the run while this turn was ending already started the reviewer's next turn, so the run goes on.
		if reviewer, ok := r.sessions.Get(ev.Session.ID); ok && (reviewer.Status == protocol.SessionStatusRunning || reviewer.Status == protocol.SessionStatusInitializing) {
			return
		}
		if run, ok, err := r.store.ReviewRunByReviewer(ev.Session.ID); err == nil && ok && run.Status == protocol.ReviewStatusRunning {
			r.completeLocked(run)
		}
		return
	}
	pending, err := r.store.ListPendingReviewSends()
	if err != nil {
		return
	}
	for _, run := range pending {
		if run.SessionID == ev.Session.ID {
			r.trySendLocked(run)
		}
	}
}

// sessionDeleted stops the run of a reviewer that was deleted mid-review.
func (r *Runner) sessionDeleted(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok, err := r.store.ReviewRunByReviewer(sessionID); err == nil && ok && run.Status == protocol.ReviewStatusRunning {
		r.completeLocked(run)
	}
}
