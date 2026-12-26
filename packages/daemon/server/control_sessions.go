//go:build !js

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/repowatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// controlSessionsTimeout bounds how long a report waits for a host, and controlGitTimeout, which is shorter, how long the host waits for git.
	controlSessionsTimeout = 7 * time.Second
	controlGitTimeout      = 5 * time.Second
	// controlGitFresh is how long what git said about a directory serves a session at work, and controlGitQuiet one that has done nothing since.
	controlGitFresh = 10 * time.Second
	controlGitQuiet = 10 * time.Minute
	controlGitReads = 4
	// controlFinishedFor is how long a finished session stays in the digest.
	controlFinishedFor = 24 * time.Hour
)

// branchReads remembers what git said about directories, so that a report on hundreds of quiet sessions does not start git for each.
type branchReads struct {
	mu sync.Mutex
	m  map[string]branchRead
}

type branchRead struct {
	branch string
	git    protocol.ControlSessionGit
}

// sessions reports on the sessions that req chooses, of this daemon and, for the control center, of its hosts. A host that cannot be asked is reported as last known.
func (c *controlCenter) sessions(ctx context.Context, req protocol.ControlSessionsRequest) protocol.ControlSessionsResponse {
	cfg := c.config()
	// The config was validated when it was read.
	needsAfter, _ := cfg.StuckAfter()
	progressAfter, _ := cfg.ProgressAfter()
	out := protocol.ControlSessionsResponse{Sessions: []protocol.ControlSessionReport{}, NeedsInputAfterSeconds: int64(needsAfter / time.Second), NoProgressAfterSeconds: int64(progressAfter / time.Second)}

	type source struct {
		host     *controlHost
		cli      *client.Client
		identity protocol.ControlSessionReport
		err      string
		reports  []protocol.ControlSessionReport
		answered bool
	}
	var sources []*source
	c.mu.Lock()
	for _, h := range c.hostsLocked() {
		if h != c.local && req.Local || req.Host != "" && !slices.Contains([]string{h.id, h.serverID}, req.Host) && !strings.EqualFold(h.name, req.Host) {
			continue
		}
		s := &source{host: h, identity: protocol.ControlSessionReport{HostID: h.id, ServerID: h.serverID, HostName: h.name, HostOffline: !h.online}}
		if h != c.local && h.online {
			s.cli, s.err = h.cli, h.err
			if h.ready && !h.reportsProgress {
				s.err = "The host runs an older Kaji; update it to see progress, git and pull request details."
			}
		}
		sources = append(sources, s)
	}
	c.mu.Unlock()

	var g errgroup.Group
	for _, s := range sources {
		g.Go(func() error {
			switch {
			case s.host == c.local:
				s.reports, s.answered = c.d.sessionReports(ctx), true
			case s.cli != nil && s.err == "":
				ctx, cancel := context.WithTimeout(ctx, controlSessionsTimeout)
				defer cancel()
				var res protocol.ControlSessionsResponse
				err := s.cli.Call(ctx, protocol.MsgControlSessionsReq, protocol.ControlSessionsRequest{Local: true}, &res)
				if err != nil {
					s.err = "The host did not answer: " + err.Error()
				} else {
					s.reports, s.answered = res.Sessions, true
				}
			}
			return nil
		})
	}
	_ = g.Wait()

	pulls := knownPulls{byURL: map[string]repowatch.Known{}, bySession: map[[2]string][]repowatch.Known{}}
	if c.d.pulls.watcher != nil {
		pulls.add(c.d.pulls.watcher.Pulls())
	}
	now := time.Now().UTC()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range sources {
		if !s.answered {
			for _, known := range s.host.sessions {
				r := baseReport(known)
				r.Incomplete = s.err
				if s.identity.HostOffline {
					r.Incomplete = "The host is offline, so git and pull request details are missing."
				}
				s.reports = append(s.reports, r)
			}
		}
		// The parents of all of the host's sessions are needed, chosen or not.
		progress := make(map[string]time.Time, len(s.reports))
		for i := range s.reports {
			r := &s.reports[i]
			if known, ok := s.host.sessions[r.SessionID]; ok && r.ProgressAt != nil && known.ProgressAt != nil && known.ProgressAt.After(*r.ProgressAt) {
				r.ProgressAt = known.ProgressAt
			}
			if r.ParentSessionID != "" && r.ProgressAt != nil && r.ProgressAt.After(progress[r.ParentSessionID]) {
				progress[r.ParentSessionID] = *r.ProgressAt
			}
		}
		for _, r := range s.reports {
			// What a host says about itself does not count, as in sendLocked.
			r.HostID, r.ServerID, r.HostName, r.HostOffline = s.identity.HostID, s.identity.ServerID, s.identity.HostName, s.identity.HostOffline
			r.TaskKey = c.taskOfLocked(r.ServerID, r.SessionID)
			pulls.fill(&r)
			at := r.ProgressAt
			if child, ok := progress[r.SessionID]; ok && at != nil && r.State == protocol.HookStateWaiting && child.After(*at) {
				at = &child
			}
			if req.Local {
				// The center that asks has its own times to call a session stuck.
				r.Complete(now, at, 0, 0)
			} else {
				r.Complete(now, at, needsAfter, progressAfter)
			}
			if chosen(&r, req) {
				out.Sessions = append(out.Sessions, r)
			}
		}
	}
	protocol.SortControlSessions(out.Sessions)
	return out
}

func chosen(r *protocol.ControlSessionReport, req protocol.ControlSessionsRequest) bool {
	switch {
	case len(req.SessionIDs) > 0 && !slices.ContainsFunc(req.SessionIDs, func(id string) bool { return id != "" && strings.HasPrefix(r.SessionID, id) }),
		len(req.States) > 0 && !slices.Contains(req.States, r.State),
		req.Stuck && r.Stuck == nil,
		req.NeedsInput && len(r.Needs) == 0:
		return false
	}
	return true
}

// baseReport is what the events of a session tell about it.
func baseReport(s protocol.ControlSession) protocol.ControlSessionReport {
	r := protocol.ControlSessionReport{
		SessionID: s.ID, Title: s.Title, ParentSessionID: s.ParentSessionID, Provider: s.Provider, Model: s.Model,
		WorkspaceID: s.WorkspaceID, Repository: s.Repository, Branch: s.Branch, State: s.State, ProgressAt: s.ProgressAt,
	}
	r.Activity, r.Percent, r.Step, r.Steps = s.Progress.Now()
	urls := s.PullRequests
	if p := s.Progress; p != nil {
		r.Phase, r.PhaseReported, r.ReportedAt, r.Tests = p.Phase, p.Phase != "", p.ReportedAt, p.Tests
		for _, n := range p.Needs {
			r.Needs = append(r.Needs, protocol.ControlNeed{SessionNeed: n})
		}
		if p.PullRequest != "" && !slices.Contains(urls, p.PullRequest) {
			urls = append(slices.Clone(urls), p.PullRequest)
		}
	}
	if len(r.Needs) == 0 && s.State == protocol.HookStateNeedsInput && s.NeedsInputSince != nil {
		r.Needs = []protocol.ControlNeed{{SessionNeed: protocol.SessionNeed{Kind: protocol.NeedInput, Text: "It asked for a permission or an answer.", Since: *s.NeedsInputSince}}}
	}
	for _, u := range urls {
		if ref, ok := protocol.ParseChangeRequestURL(u); ok {
			r.PullRequests = append(r.PullRequests, protocol.ControlSessionPullRequest{Number: ref.Number, URL: ref.URL})
		}
	}
	return r
}

// sessionReports reports on this daemon's own sessions that are not archived. Host, task and what follows from the time are for the caller to fill in.
func (d *Daemon) sessionReports(ctx context.Context) []protocol.ControlSessionReport {
	snaps := d.sessions.List("", false)
	// The sessions at work are the first to ask git for, which may run out of time.
	slices.SortStableFunc(snaps, func(a, b protocol.SessionSnapshot) int {
		return cmp.Or(quietRank(a)-quietRank(b), b.UpdatedAt.Compare(a.UpdatedAt))
	})
	out := make([]protocol.ControlSessionReport, len(snaps))
	ctx, cancel := context.WithTimeout(ctx, controlGitTimeout)
	defer cancel()
	var g errgroup.Group
	g.SetLimit(controlGitReads)
	for i, snap := range snaps {
		var ws protocol.Workspace
		out[i], ws = d.sessionReport(snap)
		g.Go(func() error {
			d.readBranch(ctx, &out[i], snap, ws)
			return nil
		})
	}
	_ = g.Wait()
	return out
}

func quietRank(a protocol.SessionSnapshot) int {
	if protocol.SessionWorking(a) {
		return 0
	}
	return 1
}

// sessionReport is the report on snap without what git says.
func (d *Daemon) sessionReport(snap protocol.SessionSnapshot) (protocol.ControlSessionReport, protocol.Workspace) {
	r := baseReport(d.controlSession(snap))
	r.Error, r.WaitingFor = snap.LastError, waitingFor(snap)
	last := snap.UpdatedAt
	if at, ok := d.sessions.LastProgressAt(snap.ID); ok {
		last = at
	}
	r.LastActivityAt = &last
	if !r.PhaseReported {
		r.Phase = observedPhase(snap)
	}
	if asked := askedNeeds(snap); len(asked) > 0 {
		reported := r.Needs
		if snap.Progress.NeedsSince() == nil {
			// baseReport only knows that there is a request.
			reported = nil
		}
		r.Needs = append(asked, reported...)
		slices.SortStableFunc(r.Needs, func(a, b protocol.ControlNeed) int { return a.Since.Compare(b.Since) })
	}

	ws, ok, err := d.store.GetWorkspace(snap.WorkspaceID)
	if err != nil || !ok {
		ws = protocol.Workspace{}
	}
	r.BaseBranch = ws.BaseBranch
	r.Directory, r.Worktree = snap.Cwd, ws.Kind == protocol.WorkspaceKindWorktree
	if snap.WorkFolder != "" {
		r.Directory, r.Worktree = snap.WorkFolder, true
	}

	refs, _ := d.store.ListSessionPRRefs(snap.ID)
	for i := range r.PullRequests {
		p := &r.PullRequests[i]
		if j := slices.IndexFunc(refs, func(ref protocol.SessionPRRef) bool { return ref.URL == p.URL }); j >= 0 {
			fillPull(p, refs[j])
		}
	}
	// The status of the workspace is of its own directory and branch.
	if st := ws.CheckoutStatus; st != nil && st.PullRequest != nil && snap.WorkFolder == "" && (st.PullRequest.HeadBranch == "" || st.PullRequest.HeadBranch == r.Branch) {
		addPull(&r, *st.PullRequest, st.UpdatedAt)
	}
	return r, ws
}

func fillPull(p *protocol.ControlSessionPullRequest, ref protocol.SessionPRRef) {
	st := ref.Status
	if st == nil {
		return
	}
	p.State, p.Review, p.Conflict, p.CheckedAt = st.State, st.ReviewDecision, st.HasConflict(), ref.CheckedAt
	p.Checks = checksWord(st.ChecksState)
	for _, c := range st.Checks {
		if c.State == "failed" {
			p.FailedChecks = append(p.FailedChecks, c.Name)
		}
	}
}

func checksWord(state string) string {
	switch state {
	case "passed":
		return protocol.ChecksPassing
	case "neutral":
		return protocol.ChecksNone
	}
	return state
}

// addPull adds the change request of a branch to r, or what it knows better to the one that is there.
func addPull(r *protocol.ControlSessionReport, info protocol.PullRequestInfo, at time.Time) {
	ref, ok := protocol.ParseChangeRequestURL(info.URL)
	if !ok {
		return
	}
	i := slices.IndexFunc(r.PullRequests, func(p protocol.ControlSessionPullRequest) bool { return p.URL == ref.URL })
	if i < 0 {
		i = len(r.PullRequests)
		r.PullRequests = append(r.PullRequests, protocol.ControlSessionPullRequest{Number: ref.Number, URL: ref.URL, State: strings.ToLower(info.State), CheckedAt: &at})
	}
	p := &r.PullRequests[i]
	p.Title, p.Draft = info.Title, info.Draft
	if p.State == "draft" {
		p.State = "open"
	}
	p.State = cmp.Or(p.State, strings.ToLower(info.State))
	if p.Checks != "" || len(info.Checks) == 0 {
		return
	}
	p.Checks = protocol.ChecksPassing
	for _, c := range info.Checks {
		switch {
		case c.Conclusion == "failure":
			p.FailedChecks = append(p.FailedChecks, c.Name)
			p.Checks = protocol.ChecksFailed
		case c.Status != "completed" && p.Checks != protocol.ChecksFailed:
			p.Checks = protocol.ChecksPending
		}
	}
}

// waitingFor names what a session between turns goes on after.
func waitingFor(snap protocol.SessionSnapshot) string {
	w := snap.WaitingOn
	if w == nil {
		return ""
	}
	count := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	var parts []string
	if n := len(w.SessionIDs); n > 0 {
		parts = append(parts, count(n, "other session", "other sessions"))
	}
	if w.Subagents > 0 {
		parts = append(parts, count(w.Subagents, "subagent", "subagents"))
	}
	if w.Lock != "" {
		parts = append(parts, "the lock "+w.Lock)
	}
	return strings.Join(parts, " and ")
}

// observedPhase guesses the phase of a session that named none from what its turn does; empty when that says nothing.
func observedPhase(snap protocol.SessionSnapshot) string {
	switch protocol.SessionActivity(snap) {
	case protocol.ActivityReading:
		return protocol.PhaseInvestigating
	case protocol.ActivityWriting, protocol.ActivityBuilding:
		return protocol.PhaseImplementing
	case protocol.ActivityTesting:
		return protocol.PhaseTesting
	case protocol.ActivityWaiting:
		return protocol.PhaseWaiting
	}
	return ""
}

// askedNeeds are the open permission requests and questions of a session.
func askedNeeds(snap protocol.SessionSnapshot) []protocol.ControlNeed {
	var out []protocol.ControlNeed
	add := func(id, kind string, since time.Time, text ...string) {
		out = append(out, protocol.ControlNeed{RequestID: id, SessionNeed: protocol.SessionNeed{Kind: kind, Text: protocol.PreviewText(cmp.Or(text...)), Since: since.UTC()}})
	}
	for _, p := range snap.PendingPermissions {
		what := cmp.Or(p.Command, p.FilePath, p.Description, p.Title)
		if what != "" && p.ToolName != "" {
			what = p.ToolName + ": " + what
		}
		add(p.ID, protocol.NeedApproval, p.CreatedAt, what, p.ToolName, "a permission")
	}
	for _, q := range snap.PendingQuestions {
		kind, text := protocol.NeedInput, q.Title
		if len(q.Questions) > 0 {
			text = cmp.Or(q.Questions[0].Question, q.Title)
			if len(q.Questions[0].Options) > 0 {
				kind = protocol.NeedDecision
			}
			if n := len(q.Questions) - 1; n > 0 {
				text += fmt.Sprintf(" (and %d more)", n)
			}
		}
		if q.Kind == "plan" {
			kind, text = protocol.NeedApproval, cmp.Or(q.Title, "a plan")
		}
		add(q.ID, kind, q.CreatedAt, text, "a question")
	}
	return out
}

// readBranch adds what git says about the directory of snap, from memory when that is recent enough.
func (d *Daemon) readBranch(ctx context.Context, r *protocol.ControlSessionReport, snap protocol.SessionSnapshot, ws protocol.Workspace) {
	if r.Directory == "" {
		return
	}
	reads := &d.control.branches
	key := r.Directory + "\x00" + ws.BaseBranch
	reads.mu.Lock()
	last, ok := reads.m[key]
	reads.mu.Unlock()
	age := time.Since(last.git.ReadAt)
	if !ok || age > controlGitFresh && (protocol.SessionWorking(snap) || last.git.ReadAt.Before(snap.UpdatedAt) || age > controlGitQuiet) {
		branch, st, err := d.git.BranchProgress(ctx, r.Directory, ws.BaseBranch)
		switch {
		case errors.Is(err, git.ErrNotRepository):
			return
		case ctx.Err() != nil:
			if !ok {
				r.Incomplete = "Git took too long to answer; ask again."
				return
			}
			// ReadAt says how old it is.
		case err != nil:
			r.Incomplete = "Git could not be read: " + err.Error()
			return
		default:
			last = branchRead{branch: branch, git: st}
			reads.mu.Lock()
			if reads.m == nil {
				reads.m = map[string]branchRead{}
			}
			for k, old := range reads.m {
				if time.Since(old.git.ReadAt) > controlFinishedFor {
					delete(reads.m, k)
				}
			}
			reads.m[key] = last
			reads.mu.Unlock()
		}
	}
	r.Git = &last.git
	r.Branch = cmp.Or(last.branch, r.Branch)
}

// knownPulls are the pull requests that the watch of the repositories has read. It knows their titles, and often their state before the host of the session does.
type knownPulls struct {
	byURL     map[string]repowatch.Known
	bySession map[[2]string][]repowatch.Known
}

func (k knownPulls) add(list []repowatch.Known) {
	for _, p := range list {
		k.byURL[p.URL] = p
		if p.Owner != nil {
			key := [2]string{p.Owner.ServerID, p.Owner.Session.ID}
			k.bySession[key] = append(k.bySession[key], p)
		}
	}
}

func (k knownPulls) fill(r *protocol.ControlSessionReport) {
	r.PullRequests = slices.Clone(r.PullRequests)
	for _, p := range k.bySession[[2]string{r.ServerID, r.SessionID}] {
		if !slices.ContainsFunc(r.PullRequests, func(have protocol.ControlSessionPullRequest) bool { return have.URL == p.URL }) {
			r.PullRequests = append(r.PullRequests, protocol.ControlSessionPullRequest{Number: p.Number, URL: p.URL})
		}
	}
	for i := range r.PullRequests {
		p := &r.PullRequests[i]
		known, ok := k.byURL[p.URL]
		if !ok {
			continue
		}
		p.Title, p.Draft = cmp.Or(known.Title, p.Title), known.Draft
		if p.CheckedAt != nil && !known.ReadAt.After(*p.CheckedAt) {
			continue
		}
		p.State, p.CheckedAt = cmp.Or(known.State, p.State), &known.ReadAt
		switch {
		case !known.ChecksKnown:
		case len(known.Failed) > 0:
			p.Checks, p.FailedChecks = protocol.ChecksFailed, known.Failed
		case !known.Settled:
			p.Checks, p.FailedChecks = protocol.ChecksPending, nil
		case p.Checks != protocol.ChecksNone:
			p.Checks, p.FailedChecks = protocol.ChecksPassing, nil
		}
	}
	slices.SortStableFunc(r.PullRequests, func(a, b protocol.ControlSessionPullRequest) int { return cmp.Compare(b.Number, a.Number) })
}

// digestSessions leaves out the sessions that finished long ago, and counts them.
func digestSessions(list []protocol.ControlSessionReport, now time.Time) (kept []protocol.ControlSessionReport, earlier int) {
	kept = []protocol.ControlSessionReport{}
	for _, r := range list {
		if finished(&r) && r.LastActivityAt != nil && now.Sub(*r.LastActivityAt) > controlFinishedFor {
			earlier++
			continue
		}
		kept = append(kept, r)
	}
	return kept, earlier
}

func finished(r *protocol.ControlSessionReport) bool {
	return r.Stuck == nil && (protocol.SessionStateFinished(r.State))
}

// sessionsNews keeps of the sessions what makes a digest worth sending: where each one is and what it needs, but no times and not what it does at the moment. That a session finished shows in the counts of its host.
func sessionsNews(list []protocol.ControlSessionReport) []protocol.ControlSessionReport {
	var out []protocol.ControlSessionReport
	for _, r := range list {
		if finished(&r) {
			continue
		}
		n := protocol.ControlSessionReport{SessionID: r.SessionID, State: r.State, Percent: r.Percent, Step: r.Step, Steps: r.Steps}
		if r.PhaseReported {
			n.Phase = r.Phase
		}
		for _, need := range r.Needs {
			n.Needs = append(n.Needs, protocol.ControlNeed{SessionNeed: protocol.SessionNeed{Kind: need.Kind, Text: need.Text}})
		}
		for _, p := range r.PullRequests {
			n.PullRequests = append(n.PullRequests, protocol.ControlSessionPullRequest{Number: p.Number, State: p.State, Checks: p.Checks})
		}
		if r.Stuck != nil {
			n.Stuck = &protocol.ControlStuck{Reason: r.Stuck.Reason}
		}
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b protocol.ControlSessionReport) int { return cmp.Compare(a.SessionID, b.SessionID) })
	return out
}
