//go:build !js

// Package repowatch follows the pull requests of GitHub repositories over REST and tells of the ones that are opened, merged, closed without a merge, waiting for a review, failing their checks or in conflict with their base. Unlike prwatch, which reads single pull requests that a session watches, it finds the pull requests itself. Requests are conditional, so a repository in which nothing happens costs none of the hour's quota.
package repowatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	stateOpen   = "open"
	stateMerged = "merged"
	stateClosed = "closed"

	// linger is how long a repository is watched after the last session in it is gone, so the merge that archives a session is still reported.
	linger = 24 * time.Hour
	// staleAfter is how long the last read may be ago for the events since then to be worth reporting, such as after a night's sleep. Beyond it the watch starts over.
	staleAfter = 72 * time.Hour
	// keepClosed is how long a closed pull request is remembered. Nothing older is reported.
	keepClosed = 14 * 24 * time.Hour
	// checkedFor is how long the checks of a pull request are read after its last update.
	checkedFor = 7 * 24 * time.Hour
	// checksPerRead bounds the pull requests whose checks one read of a repository looks at. With more of them they take turns.
	checksPerRead = 20
	// checksRetry is how long the checks of a repository are left alone after they could not be read.
	checksRetry = 5 * time.Minute
	// maxRecent bounds the events kept for the digest.
	maxRecent = 200
	// saveEvery is how often the time of the last read is written down when nothing else changes.
	saveEvery = 10 * time.Minute
)

var errDropped = errors.New("the repository is no longer watched")

// Owner is a session that may own a pull request, with its daemon.
type Owner struct {
	ServerID string               `json:"serverId"`
	Session  protocol.HookSession `json:"session"`
}

// Event is something that happened to a pull request. Owner is nil when no session is known for it.
type Event struct {
	ID          string                   `json:"id"`
	Type        string                   `json:"type"`
	Time        time.Time                `json:"time"`
	PullRequest protocol.HookPullRequest `json:"pullRequest"`
	Owner       *Owner                   `json:"owner,omitempty"`
}

// Deps connects the watcher to GitHub and to the daemon.
type Deps struct {
	// File keeps what was seen, so a restart neither repeats nor misses an event.
	File string
	// Client is signed in to GitHub.
	Client func(ctx context.Context) (*github.Client, error)
	// Refused hears that GitHub did not accept the client's sign-in.
	Refused func()
	// Owners lists the sessions that are not archived.
	Owners func() []Owner
	Emit   func(Event)
	Logf   func(format string, args ...any)
	// Interval replaces the configured one (tests).
	Interval time.Duration
}

// Watcher follows a set of repositories. Its methods may be called at the same time.
type Watcher struct {
	deps   Deps
	poller *git.ChangeRequestPoller

	mu     sync.Mutex
	closed bool
	cfg    protocol.PullRequestEventsConfig
	// observed holds the interval each repository is read at.
	observed map[string]time.Duration
	repos    map[string]*repo // by lower-case name
	recent   []Event
	rate     github.Rate
	savedAt  time.Time
}

// saved is the content of Deps.File.
type saved struct {
	Repos  map[string]*repo `json:"repos"`
	Recent []Event          `json:"recent,omitempty"`
}

// repo is what is known of a repository. Its own read, of which there is one at a time, changes it with Watcher.mu held. Merged does so too, but touches only Pulls and the state and owner in them.
type repo struct {
	Name string `json:"name"`
	// Since is when the watch began, by GitHub's clock.
	Since time.Time `json:"since,omitzero"`
	// Cursor is the newest update that was seen.
	Cursor time.Time     `json:"cursor,omitzero"`
	ETag   string        `json:"etag,omitempty"`
	ReadAt time.Time     `json:"readAt,omitzero"`
	UsedAt time.Time     `json:"usedAt"`
	Pulls  map[int]*pull `json:"pulls,omitempty"`

	reading     sync.Mutex
	err         string
	checksAfter time.Time
	// owners are the sessions at the start of the read.
	owners []Owner
}

type pull struct {
	protocol.HookPullRequest
	UpdatedAt time.Time `json:"updatedAt"`
	Requested []string  `json:"requested,omitempty"`
	Owner     *Owner    `json:"owner,omitempty"`

	// What the checks of the head commit say.
	RunsETag       string        `json:"runsEtag,omitempty"`
	StatusesETag   string        `json:"statusesEtag,omitempty"`
	FailedRuns     []failedCheck `json:"failedRuns,omitempty"`
	FailedStatuses []failedCheck `json:"failedStatuses,omitempty"`
	// Settled says that every check run has ended.
	Settled bool `json:"settled,omitempty"`
	// Reported says that the failure was reported. It is taken back once nothing fails any more, so a rerun that fails is reported again.
	Reported  bool `json:"reported,omitempty"`
	checkedAt time.Time

	// Mergeable is what GitHub last said of the merge into the base branch, nil before the first answer.
	Mergeable *bool  `json:"mergeable,omitempty"`
	MergeETag string `json:"mergeEtag,omitempty"`
}

// New reads what an earlier run saw. Nothing is watched before Sync, and nothing is read before Start.
func New(deps Deps) *Watcher {
	w := &Watcher{deps: deps, poller: git.NewChangeRequestPoller(), observed: map[string]time.Duration{}, repos: map[string]*repo{}}
	if deps.Interval > 0 {
		w.poller.Tick = min(w.poller.Tick, deps.Interval)
	}
	b, err := os.ReadFile(deps.File)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			deps.Logf("pull request events: read %s: %v", deps.File, err)
		}
		return w
	}
	var s saved
	if err := json.Unmarshal(b, &s); err != nil {
		deps.Logf("pull request events: %s cannot be read, so the watch starts over: %v", deps.File, err)
		return w
	}
	for key, r := range s.Repos {
		if r != nil {
			w.repos[key] = r
		}
	}
	w.recent = s.Recent
	return w
}

// Start begins to read the watched repositories.
func (w *Watcher) Start() { w.poller.Start() }

// Close ends the watch. No event follows it.
func (w *Watcher) Close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		if len(w.repos) > 0 {
			w.saveLocked()
		}
	}
	w.mu.Unlock()
	w.poller.Stop()
}

// Sync watches the repositories in used and those that cfg lists, and for a while those that were in use. A repository that cfg switches off is forgotten.
func (w *Watcher) Sync(used []string, cfg protocol.PullRequestEventsConfig) {
	// The config was validated when it was read.
	every, _ := cfg.Every()
	every = cmp.Or(w.deps.Interval, every)
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.cfg = cfg
	names := slices.Clone(used)
	for _, r := range cfg.Repos {
		names = append(names, r.Repo)
	}
	for _, name := range names {
		if key := strings.ToLower(name); len(cfg.Events(name)) > 0 {
			r := w.repos[key]
			if r == nil {
				r = &repo{Name: name}
				w.repos[key] = r
			}
			r.UsedAt = now
		}
	}
	for key, r := range w.repos {
		if len(cfg.Events(r.Name)) == 0 || now.Sub(r.UsedAt) > linger {
			w.poller.Unobserve(key, nil)
			delete(w.observed, key)
			delete(w.repos, key)
			continue
		}
		if w.observed[key] != every {
			w.observed[key] = every
			w.poller.Observe(key, gitHubHost, every, func(ctx context.Context) error { return w.read(ctx, key) })
		}
	}
}

// SetInterval replaces the configured interval (tests).
func (w *Watcher) SetInterval(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deps.Interval = d
}

// Soon has the repository name read within seconds, for when a session that works in it may have changed a pull request. It takes only the poller's lock, so it can be called with others held.
func (w *Watcher) Soon(name string) { w.poller.Soon(strings.ToLower(name)) }

// Repositories tells how the watch of each repository goes.
func (w *Watcher) Repositories() []protocol.WatchedRepository {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]protocol.WatchedRepository, 0, len(w.repos))
	for _, key := range slices.Sorted(maps.Keys(w.repos)) {
		r := w.repos[key]
		res := protocol.WatchedRepository{Repository: r.Name, Error: r.err}
		if !r.ReadAt.IsZero() {
			at := r.ReadAt.UTC()
			res.ReadAt = &at
		}
		out = append(out, res)
	}
	return out
}

// Recent returns the events that Forget has not dropped, the oldest first.
func (w *Watcher) Recent() []Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.recent)
}

// Known is a pull request of a watched repository as it was last read.
type Known struct {
	protocol.HookPullRequest
	Owner *Owner
	// Failed are the checks that fail on the newest commit; ChecksKnown says that they were read, and Settled that no check is still running.
	Failed      []string
	ChecksKnown bool
	Settled     bool
	ReadAt      time.Time
}

// Pulls lists the pull requests that the watcher remembers: the open ones, and those that were closed lately.
func (w *Watcher) Pulls() []Known {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Known
	for _, r := range w.repos {
		for _, p := range r.Pulls {
			k := Known{HookPullRequest: p.HookPullRequest, Owner: p.Owner, ChecksKnown: p.RunsETag != "", Settled: p.Settled, ReadAt: r.ReadAt}
			for _, c := range slices.Concat(p.FailedRuns, p.FailedStatuses) {
				k.Failed = append(k.Failed, c.Name)
			}
			out = append(out, k)
		}
	}
	return out
}

// Forget drops the recent events up to the one with the ID last.
func (w *Watcher) Forget(last string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if i := slices.IndexFunc(w.recent, func(ev Event) bool { return ev.ID == last }); i >= 0 {
		w.recent = slices.Clone(w.recent[i+1:])
		w.saveLocked()
	}
}

// Merged takes a merge that the daemon of owner learned from its session's link to the change request, on any forge. Whoever sees a merge first reports it: the read of the repository does not repeat this one, and one that the read has reported is dropped here.
func (w *Watcher) Merged(ref protocol.ChangeRequestRef, owner Owner) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	pr, onGitHub := protocol.HookPullRequest{ChangeRequestRef: ref, State: stateMerged}, ref.Host == gitHubHost
	if r := w.repos[strings.ToLower(ref.ProjectPath)]; onGitHub && r != nil && !r.Since.IsZero() {
		p := r.Pulls[ref.Number]
		if p == nil {
			p = &pull{HookPullRequest: pr, UpdatedAt: time.Now().UTC()}
			if r.Pulls == nil {
				r.Pulls = map[int]*pull{}
			}
			r.Pulls[ref.Number] = p
		} else if p.State == stateMerged {
			return
		}
		p.State, p.Owner = stateMerged, &owner
		pr = p.HookPullRequest
	}
	// Switching the watch off leaves the merges of the sessions' own pull requests; switching them off for a repository does not.
	if !onGitHub || !w.cfg.Watches() || slices.Contains(w.cfg.Events(ref.ProjectPath), protocol.HookPRMerged) {
		w.sendLocked([]Event{{Type: protocol.HookPRMerged, PullRequest: pr, Owner: &owner}})
	}
}

func (w *Watcher) saveLocked() {
	w.savedAt = time.Now()
	b, err := json.Marshal(saved{Repos: w.repos, Recent: w.recent})
	if err == nil {
		err = config.WriteFileAtomic(w.deps.File, b, 0o600)
	}
	if err != nil {
		w.deps.Logf("pull request events: save: %v", err)
	}
}

// read brings one repository up to date. Its error makes the poller back off.
func (w *Watcher) read(ctx context.Context, key string) error {
	w.mu.Lock()
	r := w.repos[key]
	w.mu.Unlock()
	if r == nil {
		return nil
	}
	r.reading.Lock()
	defer r.reading.Unlock()
	err := w.readRepo(ctx, r)
	if err != nil && ctx.Err() != nil {
		err = cmp.Or(context.Cause(ctx), err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if errors.Is(err, errDropped) {
		return nil
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg != "" && msg != r.err && !w.closed {
		w.deps.Logf("pull request events: %s: %s", r.Name, msg)
	}
	r.err = msg
	return err
}

func (w *Watcher) readRepo(ctx context.Context, r *repo) error {
	cl, err := w.deps.Client(ctx)
	if err != nil {
		return err
	}
	r.owners = w.deps.Owners()
	if r.Since.IsZero() || time.Since(r.ReadAt) > staleAfter {
		err = w.begin(ctx, cl, r)
	} else {
		err = w.follow(ctx, cl, r)
	}
	if err != nil {
		return err
	}
	if !w.low(5) {
		if err := w.readChecks(ctx, cl, r); err != nil {
			return err
		}
	}
	if w.low(20) {
		w.mu.Lock()
		defer w.mu.Unlock()
		return &git.RateLimitError{Host: gitHubHost, ResetAt: w.rate.Reset.Time}
	}
	return nil
}

// begin takes over the open pull requests as they are. What happened before the watch is not reported.
func (w *Watcher) begin(ctx context.Context, cl *github.Client, r *repo) error {
	list, err := w.listPulls(ctx, cl, r.Name, stateOpen, openPageSize, "", time.Time{})
	if err != nil {
		return err
	}
	return w.commit(r, func() []Event {
		r.Since, r.Cursor, r.ETag, r.ReadAt, r.Pulls = list.date, list.date, "", time.Now(), map[int]*pull{}
		for _, pr := range list.pulls {
			r.Pulls[pr.GetNumber()] = &pull{HookPullRequest: describe(r.Name, pr), UpdatedAt: pr.GetUpdatedAt().Time, Requested: reviewers(r.Name, pr)}
		}
		w.savedAt = time.Time{}
		return nil
	})
}

// follow reads the pull requests that were updated since the last read.
func (w *Watcher) follow(ctx context.Context, cl *github.Client, r *repo) error {
	list, err := w.listPulls(ctx, cl, r.Name, "all", pullPageSize, r.ETag, r.Cursor)
	if err != nil {
		return err
	}
	return w.commit(r, func() []Event {
		r.ReadAt = time.Now()
		if list.unchanged {
			return nil
		}
		r.ETag = list.etag
		slices.SortStableFunc(list.pulls, func(a, b *github.PullRequest) int { return a.GetUpdatedAt().Compare(b.GetUpdatedAt().Time) })
		var events []Event
		for _, pr := range list.pulls {
			events = append(events, r.apply(pr)...)
		}
		floor := r.floor()
		maps.DeleteFunc(r.Pulls, func(_ int, p *pull) bool { return p.State != stateOpen && p.UpdatedAt.Before(floor) })
		return events
	})
}

// floor is the time before which nothing is reported, since it was before the watch or what was known of it is forgotten.
func (r *repo) floor() time.Time {
	if t := time.Now().Add(-keepClosed); t.After(r.Since) {
		return t
	}
	return r.Since
}

// apply takes over what pr is now and returns the difference as events.
func (r *repo) apply(pr *github.PullRequest) []Event {
	next, updated := describe(r.Name, pr), pr.GetUpdatedAt().Time
	requested := reviewers(r.Name, pr)
	if updated.After(r.Cursor) {
		r.Cursor = updated
	}
	p := r.Pulls[next.Number]
	known := p != nil
	if known && next.State != stateMerged && (p.State == stateMerged || updated.Before(p.UpdatedAt)) {
		// An older answer than the last one, from a server of GitHub that lags behind. A merge is final.
		return nil
	}
	floor := r.floor()
	var opened, ended, asked bool
	if known {
		opened = p.State != stateOpen && next.State == stateOpen
		ended = p.State == stateOpen && next.State != stateOpen
		asked = true
	} else {
		// The oldest open pull requests of a large repository, and closed ones that were forgotten, turn up late.
		p = &pull{}
		opened = !pr.GetCreatedAt().Before(floor)
		if opened {
			// So that one that is in conflict from the start is reported.
			p.Mergeable = new(true)
		}
		// A merge closes it at the same time.
		ended = next.State != stateOpen && !pr.GetClosedAt().Before(floor)
		asked = opened
	}
	if next.HeadSHA != p.HeadSHA {
		p.RunsETag, p.StatusesETag, p.FailedRuns, p.FailedStatuses, p.Settled, p.Reported, p.checkedAt = "", "", nil, nil, false, false, time.Time{}
	}
	var fresh []string
	if asked && next.State == stateOpen {
		for _, name := range requested {
			if !slices.Contains(p.Requested, name) {
				fresh = append(fresh, name)
			}
		}
	}
	p.HookPullRequest, p.UpdatedAt, p.Requested = next, updated, requested
	if r.Pulls == nil {
		r.Pulls = map[int]*pull{}
	}
	r.Pulls[next.Number] = p

	var events []Event
	if opened {
		events = append(events, Event{Type: protocol.HookPROpened, PullRequest: next})
	}
	if len(fresh) > 0 {
		ev := Event{Type: protocol.HookPRReviewRequested, PullRequest: next}
		ev.PullRequest.Reviewers = fresh
		events = append(events, ev)
	}
	if ended {
		typ := protocol.HookPRClosed
		if next.State == stateMerged {
			typ = protocol.HookPRMerged
		}
		events = append(events, Event{Type: typ, PullRequest: next})
	}
	return events
}

// readChecks looks at the checks of the open pull requests, those with running checks first, and at whether they can be merged.
func (w *Watcher) readChecks(ctx context.Context, cl *github.Client, r *repo) error {
	if time.Now().Before(r.checksAfter) {
		return nil
	}
	var due []*pull
	w.mu.Lock()
	wanted := w.cfg.Events(r.Name)
	checks, conflicts := slices.Contains(wanted, protocol.HookPRChecksFailed), slices.Contains(wanted, protocol.HookPRConflict)
	if checks || conflicts {
		for _, p := range r.Pulls {
			if p.State == stateOpen && p.HeadSHA != "" && time.Since(p.UpdatedAt) < checkedFor {
				due = append(due, p)
			}
		}
	}
	w.mu.Unlock()
	slices.SortFunc(due, func(a, b *pull) int {
		if a.Settled != b.Settled {
			if b.Settled {
				return -1
			}
			return 1
		}
		return cmp.Or(a.checkedAt.Compare(b.checkedAt), cmp.Compare(b.Number, a.Number))
	})
	for _, p := range due[:min(len(due), checksPerRead)] {
		var err error
		if checks {
			err = w.readPullChecks(ctx, cl, r, p)
		}
		if err == nil && conflicts {
			err = w.readMergeable(ctx, cl, r, p)
		}
		if err != nil {
			var limited *git.RateLimitError
			if errors.As(err, &limited) || errors.Is(err, errDropped) || ctx.Err() != nil {
				return err
			}
			// A sign-in without access to checks can still read the pull requests.
			w.deps.Logf("pull request events: checks of %s#%d: %v", r.Name, p.Number, err)
			r.checksAfter = time.Now().Add(checksRetry)
			return nil
		}
	}
	return nil
}

// readMergeable reports p when GitHub finds a conflict with the base branch where there was none. The list of pull requests does not say so, and a merge of another pull request changes it without an update of this one.
func (w *Watcher) readMergeable(ctx context.Context, cl *github.Client, r *repo, p *pull) error {
	mergeable, tag, err := w.mergeable(ctx, cl, r.Name, p.Number, p.MergeETag)
	if err != nil {
		return err
	}
	return w.commit(r, func() []Event {
		p.checkedAt = time.Now()
		// GitHub works it out after it was asked, so the answer comes with a later read.
		if mergeable == nil {
			return nil
		}
		before := p.Mergeable
		p.Mergeable, p.MergeETag = mergeable, tag
		if *mergeable || before == nil || !*before || p.State != stateOpen {
			return nil
		}
		return []Event{{Type: protocol.HookPRConflict, PullRequest: p.HookPullRequest}}
	})
}

func (w *Watcher) readPullChecks(ctx context.Context, cl *github.Client, r *repo, p *pull) error {
	runs, pending, runsTag, sameRuns, err := w.checkRuns(ctx, cl, r.Name, p.HeadSHA, p.RunsETag)
	if err != nil {
		return err
	}
	statuses, statusesTag, sameStatuses, err := w.statuses(ctx, cl, r.Name, p.HeadSHA, p.StatusesETag)
	if err != nil {
		return err
	}
	return w.commit(r, func() []Event {
		p.checkedAt = time.Now()
		if !sameRuns {
			p.FailedRuns, p.RunsETag, p.Settled = runs, runsTag, !pending
		}
		if !sameStatuses {
			p.FailedStatuses, p.StatusesETag = statuses, statusesTag
		}
		failed := slices.Concat(p.FailedRuns, p.FailedStatuses)
		if len(failed) == 0 {
			p.Reported = false
			return nil
		}
		floor := r.floor()
		if p.State != stateOpen || p.Reported || !slices.ContainsFunc(failed, func(c failedCheck) bool { return c.At.After(floor) }) {
			return nil
		}
		p.Reported = true
		ev := Event{Type: protocol.HookPRChecksFailed, PullRequest: p.HookPullRequest}
		for _, c := range failed {
			ev.PullRequest.FailedChecks = append(ev.PullRequest.FailedChecks, c.HookCheck)
		}
		return []Event{ev}
	})
}

// commit changes r with change and sends the events it returns. They are saved first, so that a restart does not send them again.
func (w *Watcher) commit(r *repo, change func() []Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.repos[strings.ToLower(r.Name)] != r {
		return errDropped
	}
	found := change()
	for _, p := range r.Pulls {
		// A session keeps its pull request after it is archived, which a merge can do before the merge is seen here.
		if p.State == stateOpen && p.Owner == nil || slices.ContainsFunc(found, func(ev Event) bool { return ev.PullRequest.Number == p.Number }) {
			p.Owner = ownerOf(p.HookPullRequest, p.Owner, r.owners)
		}
	}
	wanted := w.cfg.Events(r.Name)
	var events []Event
	for _, ev := range found {
		if slices.Contains(wanted, ev.Type) {
			ev.Owner = r.Pulls[ev.PullRequest.Number].Owner
			events = append(events, ev)
		}
	}
	if len(found) > 0 || time.Since(w.savedAt) > saveEvery {
		w.sendLocked(events)
	}
	return nil
}

// sendLocked saves the state with events in it, and then sends them.
func (w *Watcher) sendLocked(events []Event) {
	now := time.Now().UTC()
	for i := range events {
		events[i].ID, events[i].Time = uuid.NewString(), now
	}
	w.recent = append(w.recent, events...)
	if over := len(w.recent) - maxRecent; over > 0 {
		w.recent = slices.Clone(w.recent[over:])
	}
	w.saveLocked()
	for _, ev := range events {
		w.deps.Emit(ev)
	}
}

// ownerOf finds the session a pull request belongs to: the one that opened it, else the one it was found to belong to before, else one that has its branch checked out.
func ownerOf(pr protocol.HookPullRequest, last *Owner, owners []Owner) *Owner {
	headRepo := cmp.Or(pr.HeadRepository, pr.ProjectPath)
	rank := func(o Owner) int {
		s := o.Session
		switch {
		case slices.Contains(s.PullRequests, pr.URL):
			return 3
		case last != nil && o.ServerID == last.ServerID && s.ID == last.Session.ID:
			return 2
		case s.Branch != "" && s.Branch == pr.Branch && s.Branch != pr.BaseBranch && strings.EqualFold(s.Repository, headRepo):
			return 1
		}
		return 0
	}
	var best *Owner
	for i := range owners {
		o := &owners[i]
		if rank(*o) == 0 {
			continue
		}
		// A worker in its parent's workspace has the same branch; the parent answers for it.
		if best == nil || cmp.Or(cmp.Compare(rank(*o), rank(*best)), cmp.Compare(b2i(o.Session.ParentSessionID == ""), b2i(best.Session.ParentSessionID == "")), cmp.Compare(best.Session.ID, o.Session.ID)) > 0 {
			best = o
		}
	}
	if best == nil || last != nil && rank(*best) == 1 {
		return cmp.Or(last, best)
	}
	found := *best
	return &found
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
