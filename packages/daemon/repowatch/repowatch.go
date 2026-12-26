//go:build !js

// Package repowatch follows the pull requests of GitHub repositories over REST and tells of the ones that are opened, merged, closed without a merge, ready for or waiting for a review, reviewed, failing their checks, behind their base or in conflict with it. Unlike prwatch, which reads single pull requests that a session watches, it finds the pull requests itself. Requests are conditional, so a repository in which nothing happens costs none of the hour's quota. With a webhook GitHub delivers the changes instead, and a repository is read only to catch up on what was not delivered.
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
	// glanceEvery is how often the list of pull requests is looked at, so that one that was opened or merged is told of within seconds. While nothing changes GitHub does not count these requests. What takes requests for each pull request is read at the configured interval.
	glanceEvery = 5 * time.Second
	// After a merge or a push the merge states are read hurriedReads times more, hurryGap apart, because GitHub works them out only after it was asked.
	hurryGap     = 10 * time.Second
	hurriedReads = 3
	// maxRecent bounds the events kept for the digest.
	maxRecent = 200
	// saveEvery is how often the time of the last read is written down when nothing else changes.
	saveEvery = 10 * time.Minute
	// catchUpRetry is the first wait before a repository that could not be read is tried again, with a webhook.
	catchUpRetry = 30 * time.Second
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
	// Redact takes the secrets out of what people wrote.
	Redact func(string) string
	Logf   func(format string, args ...any)
	// Interval replaces the configured one (tests).
	Interval time.Duration
	// Settle replaces settleDelay (tests).
	Settle time.Duration
}

// Watcher follows a set of repositories. Its methods may be called at the same time.
type Watcher struct {
	deps   Deps
	poller *git.ChangeRequestPoller
	// ctx ends the jobs, which are what a delivery leaves to be looked up.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	closed bool
	cfg    protocol.PullRequestEventsConfig
	// observed holds the interval each repository is read at, 0 for one that GitHub delivers.
	observed map[string]time.Duration
	// listening says that deliveries can arrive.
	listening bool
	jobs      map[string]*job
	repos     map[string]*repo // by lower-case name
	recent    []Event
	rate      github.Rate
	savedAt   time.Time
}

// saved is the content of Deps.File.
type saved struct {
	Repos  map[string]*repo `json:"repos"`
	Recent []Event          `json:"recent,omitempty"`
}

// repo is what is known of a repository. It is only changed with Watcher.mu held: by its own read, of which there is one at a time, by the deliveries of GitHub with their jobs, and by Merged.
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
	// DeliveredAt is when GitHub last delivered something, and HeardAt until when it could have.
	DeliveredAt time.Time `json:"deliveredAt,omitzero"`
	HeardAt     time.Time `json:"heardAt,omitzero"`

	// Tips are the newest commits of the base branches of open pull requests.
	Tips map[string]branchTip `json:"tips,omitempty"`
	// CommentsSince is when the watch of the comments began, and LastComment the newest one on the code.
	CommentsSince time.Time `json:"commentsSince,omitzero"`
	LastComment   int64     `json:"lastComment,omitempty"`
	CommentsETag  string    `json:"commentsEtag,omitempty"`

	reading sync.Mutex
	err     string
	// caughtUp says that the repository was read since deliveries can arrive.
	caughtUp bool
	// checksAfter belongs to the read.
	checksAfter time.Time
	// moreAfter does the same for the comments and the base branches.
	moreAfter time.Time
	// fullAt is when everything was read last, and mergesAt when the merge states were.
	fullAt, mergesAt time.Time
	// changed says that the last list had something new, and hurried how many reads of the merge states it is still to cause.
	changed bool
	hurried int
}

type branchTip struct {
	SHA  string `json:"sha"`
	ETag string `json:"etag,omitempty"`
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
	Runs           checkSummary  `json:"runs,omitzero"`
	Statuses       checkSummary  `json:"statuses,omitzero"`
	// Settled says that every check run has ended.
	Settled bool `json:"settled,omitempty"`
	// Reported says that the failure was reported. It is taken back once nothing fails any more, so a rerun that fails is reported again.
	Reported bool `json:"reported,omitempty"`
	// Passed says that all checks passed and that this was reported. A failure takes it back.
	Passed    bool `json:"passed,omitempty"`
	checkedAt time.Time

	// Mergeable is what GitHub last said of the merge into the base branch, nil before the first answer.
	Mergeable *bool  `json:"mergeable,omitempty"`
	MergeETag string `json:"mergeEtag,omitempty"`

	// Behind says whether the base branch had commits that the head did not have, by the two commits that were compared last; nil before the first comparison.
	Behind       *bool  `json:"behind,omitempty"`
	ComparedHead string `json:"comparedHead,omitempty"`
	ComparedTip  string `json:"comparedTip,omitempty"`

	// LastReview is the newest review. The reviews were read at ReviewsAt, by GitHub's clock, when the last update was ReviewsOf.
	LastReview  int64     `json:"lastReview,omitempty"`
	ReviewsAt   time.Time `json:"reviewsAt,omitzero"`
	ReviewsOf   time.Time `json:"reviewsOf,omitzero"`
	ReviewsETag string    `json:"reviewsEtag,omitempty"`
	// reviewed says that GitHub delivered a review.
	reviewed bool
}

// New reads what an earlier run saw. Nothing is watched before Sync, and nothing is read before Start.
func New(deps Deps) *Watcher {
	w := &Watcher{deps: deps, poller: git.NewChangeRequestPoller(), observed: map[string]time.Duration{}, repos: map[string]*repo{}, jobs: map[string]*job{}}
	w.ctx, w.cancel = context.WithCancel(context.Background())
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
	w.cancel()
	w.poller.Stop()
	w.wg.Wait()
}

// Sync watches the repositories in used and those that cfg lists, and for a while those that were in use. A repository that cfg switches off is forgotten.
func (w *Watcher) Sync(used []string, cfg protocol.PullRequestEventsConfig) {
	every := min(w.every(cfg), glanceEvery)
	if w.deps.Interval > 0 {
		every = w.deps.Interval
	}
	if cfg.Webhook.On() {
		every = 0
	}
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
		if last, ok := w.observed[key]; !ok || last != every {
			w.observeLocked(key, every)
		}
	}
}

// every is the time between two reads of everything.
func (w *Watcher) every(cfg protocol.PullRequestEventsConfig) time.Duration {
	// The config was validated when it was read.
	every, _ := cfg.Every()
	return cmp.Or(w.deps.Interval, every)
}

// SetInterval replaces the configured interval (tests).
func (w *Watcher) SetInterval(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deps.Interval = d
}

// Soon has the repository name read within seconds, for when a session that works in it may have changed a pull request. It takes only the poller's lock, so it can be called with others held.
func (w *Watcher) Soon(name string) { w.poller.Soon(strings.ToLower(name)) }

// observeLocked reads a repository at an interval, or with 0 until that has worked once.
func (w *Watcher) observeLocked(key string, every time.Duration) {
	w.observed[key] = every
	if every > 0 {
		w.poller.Observe(key, gitHubHost, every, func(ctx context.Context) error { return w.read(ctx, key) })
		return
	}
	w.repos[key].caughtUp = false
	var stop func()
	stop = w.poller.Observe(key, gitHubHost, cmp.Or(w.deps.Interval, catchUpRetry), func(ctx context.Context) error {
		err := w.read(ctx, key)
		if err == nil {
			w.mu.Lock()
			defer w.mu.Unlock()
			stop()
		}
		return err
	})
}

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
		if !r.DeliveredAt.IsZero() {
			at := r.DeliveredAt.UTC()
			res.DeliveredAt = &at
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
	// Mergeable is nil while GitHub has not said whether it merges without conflicts.
	Mergeable *bool
	Behind    bool
	ReadAt    time.Time
}

// Pulls lists the pull requests that the watcher remembers: the open ones, and those that were closed lately.
func (w *Watcher) Pulls() []Known {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Known
	for _, r := range w.repos {
		for _, p := range r.Pulls {
			k := Known{HookPullRequest: p.HookPullRequest, Owner: p.Owner, ChecksKnown: p.RunsETag != "", Settled: p.Settled, Mergeable: p.Mergeable, Behind: p.Behind != nil && *p.Behind, ReadAt: r.ReadAt}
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
	if errors.Is(err, errDropped) {
		return nil
	}
	w.note(r, err)
	return err
}

// note keeps why the last request about r failed, nil when it did not.
func (w *Watcher) note(r *repo, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg != "" && msg != r.err && !w.closed {
		w.deps.Logf("pull request events: %s: %s", r.Name, msg)
	}
	r.err = msg
}

func (w *Watcher) readRepo(ctx context.Context, r *repo) error {
	cl, err := w.deps.Client(ctx)
	if err != nil {
		return err
	}
	owners := w.deps.Owners()
	w.mu.Lock()
	last := r.ReadAt
	if r.HeardAt.After(last) {
		last = r.HeardAt
	}
	fresh := r.Since.IsZero() || r.ReadAt.IsZero() || time.Since(last) > staleAfter
	w.mu.Unlock()
	if fresh {
		err = w.begin(ctx, cl, r, owners)
	} else {
		err = w.follow(ctx, cl, r, owners)
	}
	if err != nil {
		return err
	}
	now := time.Now()
	w.mu.Lock()
	// Half a glance of tolerance keeps the interval from growing by a whole one.
	full := fresh || w.cfg.Webhook.On() || now.Sub(r.fullAt) >= w.every(w.cfg)-glanceEvery/2
	merges := full || r.hurried > 0 && now.Sub(r.mergesAt) >= hurryGap
	more := full || r.changed
	w.mu.Unlock()
	if !w.low(5) {
		if merges {
			if err := w.readChecks(ctx, cl, r, owners, full); err != nil {
				return err
			}
		}
		if more {
			if err := w.readMore(ctx, cl, r, owners); err != nil {
				return err
			}
		}
	}
	w.mu.Lock()
	r.changed = false
	if merges {
		r.mergesAt, r.hurried = now, max(0, r.hurried-1)
	}
	if full {
		r.fullAt = now
	}
	w.mu.Unlock()
	w.mu.Lock()
	if w.cfg.Webhook.On() && w.repos[strings.ToLower(r.Name)] == r {
		r.caughtUp = true
		w.conflictsLaterLocked(r, "")
	}
	w.mu.Unlock()
	return w.reserve()
}

// reserve is an error that waits for the next hour while nearly nothing is left of this one's requests.
func (w *Watcher) reserve() error {
	if !w.low(20) {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return &git.RateLimitError{Host: gitHubHost, ResetAt: w.rate.Reset.Time}
}

// begin takes over the open pull requests as they are. What happened before the watch is not reported.
func (w *Watcher) begin(ctx context.Context, cl *github.Client, r *repo, owners []Owner) error {
	list, err := w.listPulls(ctx, cl, r.Name, stateOpen, openPageSize, "", time.Time{})
	if err != nil {
		return err
	}
	return w.commit(r, owners, func() []Event {
		before := r.Pulls
		r.Since, r.Cursor, r.ETag, r.ReadAt, r.Pulls = list.date, list.date, "", time.Now(), map[int]*pull{}
		for _, pr := range list.pulls {
			r.Pulls[pr.GetNumber()] = &pull{HookPullRequest: describe(r.Name, pr), UpdatedAt: pr.GetUpdatedAt().Time, Requested: reviewers(r.Name, pr)}
		}
		// What was delivered during the request is newer than its answer.
		for n, p := range before {
			if listed := r.Pulls[n]; listed != nil && p.UpdatedAt.After(listed.UpdatedAt) || listed == nil && !p.UpdatedAt.Before(list.date) {
				r.Pulls[n] = p
			}
		}
		// The comments begin with it.
		r.CommentsSince = time.Time{}
		w.savedAt = time.Time{}
		return nil
	})
}

// follow reads the pull requests that were updated since the last read.
func (w *Watcher) follow(ctx context.Context, cl *github.Client, r *repo, owners []Owner) error {
	w.mu.Lock()
	etag, cursor := r.ETag, r.Cursor
	w.mu.Unlock()
	list, err := w.listPulls(ctx, cl, r.Name, "all", pullPageSize, etag, cursor)
	if err != nil {
		return err
	}
	return w.commit(r, owners, func() []Event {
		r.ReadAt = time.Now()
		if list.unchanged {
			return nil
		}
		r.ETag = list.etag
		slices.SortStableFunc(list.pulls, func(a, b *github.PullRequest) int { return a.GetUpdatedAt().Compare(b.GetUpdatedAt().Time) })
		var events []Event
		r.changed = true
		for _, pr := range list.pulls {
			// A new commit can end or cause a conflict of its own pull request, and a merge those of all others.
			if p := r.Pulls[pr.GetNumber()]; p == nil || p.HeadSHA != pr.GetHead().GetSHA() || p.State != stateMerged && pr.MergedAt != nil {
				r.hurried = hurriedReads
			}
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
			p.Mergeable, p.Behind = new(true), new(false)
		}
		// A merge closes it at the same time.
		ended = next.State != stateOpen && !pr.GetClosedAt().Before(floor)
		asked = opened
	}
	if next.BaseBranch != p.BaseBranch {
		p.ComparedHead = ""
	}
	if next.HeadSHA != p.HeadSHA {
		p.RunsETag, p.StatusesETag, p.FailedRuns, p.FailedStatuses, p.Runs, p.Statuses = "", "", nil, nil, checkSummary{}, checkSummary{}
		p.Settled, p.Reported, p.Passed, p.checkedAt = false, false, false, time.Time{}
	}
	ready := known && p.State == stateOpen && next.State == stateOpen && p.Draft && !next.Draft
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
	if ready {
		events = append(events, Event{Type: protocol.HookPRReady, PullRequest: next})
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

// readChecks looks at whether the open pull requests can be merged, and with full at their checks, those with running checks first.
func (w *Watcher) readChecks(ctx context.Context, cl *github.Client, r *repo, owners []Owner, full bool) error {
	if time.Now().Before(r.checksAfter) {
		return nil
	}
	var due []*pull
	w.mu.Lock()
	// With a webhook all merge states are asked for at once (conflictsLaterLocked).
	checks, conflicts := full && w.wantsChecksLocked(r), !w.cfg.Webhook.On() && w.wantsConflictsLocked(r)
	if checks || conflicts {
		for _, p := range r.Pulls {
			if p.State == stateOpen && p.HeadSHA != "" && time.Since(p.UpdatedAt) < checkedFor {
				due = append(due, p)
			}
		}
	}
	slices.SortFunc(due, func(a, b *pull) int {
		if a.Settled != b.Settled {
			if b.Settled {
				return -1
			}
			return 1
		}
		return cmp.Or(a.checkedAt.Compare(b.checkedAt), cmp.Compare(b.Number, a.Number))
	})
	w.mu.Unlock()
	for _, p := range due[:min(len(due), checksPerRead)] {
		var err error
		if checks {
			err = w.readPullChecks(ctx, cl, r, p, owners)
		}
		if err == nil && conflicts {
			err = w.readMergeable(ctx, cl, r, p, owners)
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
func (w *Watcher) readMergeable(ctx context.Context, cl *github.Client, r *repo, p *pull, owners []Owner) error {
	w.mu.Lock()
	number, etag := p.Number, p.MergeETag
	w.mu.Unlock()
	mergeable, tag, err := w.mergeable(ctx, cl, r.Name, number, etag)
	if err != nil {
		return err
	}
	return w.commit(r, owners, func() []Event {
		p.checkedAt = time.Now()
		// GitHub works it out after it was asked, so the answer comes with a later read.
		if mergeable == nil {
			return nil
		}
		p.MergeETag = tag
		return p.merges(*mergeable)
	})
}

// merges takes over whether GitHub can merge p, and reports a conflict that was not there before, or one that is gone.
func (p *pull) merges(can bool) []Event {
	before := p.Mergeable
	p.Mergeable = &can
	if before == nil || *before == can || p.State != stateOpen {
		return nil
	}
	typ := protocol.HookPRConflict
	if can {
		typ = protocol.HookPRConflictSolved
	}
	return []Event{{Type: typ, PullRequest: p.HookPullRequest}}
}

func (w *Watcher) wantsConflictsLocked(r *repo) bool {
	wanted := w.cfg.Events(r.Name)
	return slices.Contains(wanted, protocol.HookPRConflict) || slices.Contains(wanted, protocol.HookPRConflictSolved)
}

func (w *Watcher) wantsChecksLocked(r *repo) bool {
	wanted := w.cfg.Events(r.Name)
	return slices.Contains(wanted, protocol.HookPRChecksFailed) || slices.Contains(wanted, protocol.HookPRChecksPassed)
}

func (w *Watcher) readPullChecks(ctx context.Context, cl *github.Client, r *repo, p *pull, owners []Owner) error {
	w.mu.Lock()
	number, sha, runsTag, statusesTag := p.Number, p.HeadSHA, p.RunsETag, p.StatusesETag
	w.mu.Unlock()
	runs, runsTag, sameRuns, err := w.checkRuns(ctx, cl, r.Name, sha, runsTag)
	if err != nil {
		return err
	}
	statuses, statusesTag, sameStatuses, err := w.statuses(ctx, cl, r.Name, sha, statusesTag)
	if err != nil {
		return err
	}
	return w.commit(r, owners, func() []Event {
		if r.Pulls[number] != p || p.HeadSHA != sha {
			// A delivery brought a newer commit during the requests.
			return nil
		}
		p.checkedAt = time.Now()
		if !sameRuns {
			p.FailedRuns, p.Runs, p.RunsETag, p.Settled = runs.failed, runs.checkSummary, runsTag, runs.Count > 0 && !runs.Running
		}
		if !sameStatuses {
			p.FailedStatuses, p.Statuses, p.StatusesETag = statuses.failed, statuses.checkSummary, statusesTag
		}
		failed := slices.Concat(p.FailedRuns, p.FailedStatuses)
		floor := r.floor()
		if len(failed) == 0 {
			p.Reported = false
			if p.State != stateOpen || p.Passed || p.Runs.Count+p.Statuses.Count == 0 || !p.Runs.good() || !p.Statuses.good() {
				return nil
			}
			p.Passed = true
			if !p.Runs.Last.After(floor) && !p.Statuses.Last.After(floor) {
				return nil
			}
			return []Event{{Type: protocol.HookPRChecksPassed, PullRequest: p.HookPullRequest}}
		}
		p.Passed = false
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

// commit changes r with change and sends the events it returns, with the session among owners that each belongs to. They are saved first, so that a restart does not send them again.
func (w *Watcher) commit(r *repo, owners []Owner, change func() []Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.commitLocked(r, owners, change)
}

func (w *Watcher) commitLocked(r *repo, owners []Owner, change func() []Event) error {
	if w.closed || w.repos[strings.ToLower(r.Name)] != r {
		return errDropped
	}
	found := change()
	for _, p := range r.Pulls {
		// A session keeps its pull request after it is archived, which a merge can do before the merge is seen here.
		if p.State == stateOpen && p.Owner == nil || slices.ContainsFunc(found, func(ev Event) bool { return ev.PullRequest.Number == p.Number }) {
			p.Owner = ownerOf(p.HookPullRequest, p.Owner, owners)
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
