//go:build !js

package repowatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// settleDelay is how long after a delivery GitHub is asked for what it leaves open. The checks of a commit report in bursts, and one answer covers a burst.
	settleDelay = 3 * time.Second
	// jobTries is how often GitHub is asked before a job gives up, each time after twice the wait of the time before.
	jobTries = 6
	// limitedWait is the least wait after a limit.
	limitedWait = 10 * time.Second
	// deliveryAge is how old the news in the first delivery of a repository can be.
	deliveryAge = time.Minute
)

// job looks something up after deliveries. again says that another one asked for it since it began.
type job struct{ again bool }

// Deliver takes a webhook delivery of GitHub, whose signature the caller has checked, and reports whether it was of use. The events that it causes are saved when it returns. Order and repetition do not matter: a delivery that is older than what is known changes nothing.
func (w *Watcher) Deliver(event string, payload []byte) (bool, error) {
	if !slices.Contains([]string{"pull_request", "push", "check_run", "check_suite", "status", "pull_request_review", "pull_request_review_comment"}, event) {
		return false, nil
	}
	parsed, err := github.ParseWebHook(event, payload)
	if err != nil {
		return false, err
	}
	var name string
	var change func(r *repo) []Event
	checked := func(sha string) func(*repo) []Event {
		return func(r *repo) []Event {
			w.checksLaterLocked(r, sha)
			return nil
		}
	}
	switch e := parsed.(type) {
	case *github.PullRequestEvent:
		pr := e.GetPullRequest()
		if pr.GetNumber() == 0 {
			return false, errors.New("the delivery has no pull request")
		}
		name = e.GetRepo().GetFullName()
		change = func(r *repo) []Event {
			// The cursor stays where the last read left it, so the next one also finds what was not delivered in between.
			cursor := r.Cursor
			events := r.apply(pr)
			r.Cursor = cursor
			pushed := slices.Contains([]string{"opened", "reopened", "synchronize"}, e.GetAction())
			if pushed {
				// The checks may have ended before the pull request was opened.
				w.checksLaterLocked(r, pr.GetHead().GetSHA())
			}
			if pushed || e.GetAction() == "edited" && e.GetChanges().GetBase() != nil {
				w.conflictsLaterLocked(r, pr.GetBase().GetRef())
				w.behindLaterLocked(r, pr.GetBase().GetRef())
			}
			return events
		}
	case *github.PushEvent:
		// GitHub has no event for a conflict. A push to the base branch causes them.
		branch, ok := strings.CutPrefix(e.GetRef(), "refs/heads/")
		if !ok || e.GetDeleted() {
			return false, nil
		}
		name = e.GetRepo().GetFullName()
		change = func(r *repo) []Event {
			w.conflictsLaterLocked(r, branch)
			w.behindLaterLocked(r, branch)
			return nil
		}
	case *github.PullRequestReviewEvent:
		if e.GetAction() != "submitted" {
			return false, nil
		}
		name = e.GetRepo().GetFullName()
		change = func(r *repo) []Event {
			w.commentsLaterLocked(r, e.GetPullRequest().GetNumber())
			return nil
		}
	case *github.PullRequestReviewCommentEvent:
		if e.GetAction() != "created" {
			return false, nil
		}
		name = e.GetRepo().GetFullName()
		change = func(r *repo) []Event {
			w.commentsLaterLocked(r, 0)
			return nil
		}
	case *github.CheckRunEvent:
		name, change = e.GetRepo().GetFullName(), checked(e.GetCheckRun().GetHeadSHA())
	case *github.CheckSuiteEvent:
		name, change = e.GetRepo().GetFullName(), checked(e.GetCheckSuite().GetHeadSHA())
	case *github.StatusEvent:
		name, change = e.GetRepo().GetFullName(), checked(e.GetSHA())
	}
	if !protocol.ValidGitHubRepository(name) {
		return false, errors.New("the delivery names no repository")
	}

	owners := w.deps.Owners()
	now := time.Now()
	key := strings.ToLower(name)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || !w.cfg.Webhook.On() || len(w.cfg.Events(name)) == 0 {
		return false, nil
	}
	r := w.repos[key]
	if r == nil {
		// Whoever sets up the webhook of a repository wants its events, also without a session in it.
		r = &repo{Name: name}
		w.repos[key] = r
		w.observeLocked(key, 0)
	}
	if r.Since.IsZero() {
		r.Since = now.Add(-deliveryAge)
	}
	r.UsedAt, r.DeliveredAt = now, now
	return true, w.commitLocked(r, owners, func() []Event { return change(r) })
}

// Listening says whether deliveries can arrive. GitHub does not repeat the ones that fail, so each time they can again the repositories are read once.
func (w *Watcher) Listening(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	began := on && !w.listening
	w.listening = on
	if !on {
		return
	}
	now, heard := time.Now(), false
	for key, r := range w.repos {
		every, ok := w.observed[key]
		switch {
		case !ok || every != 0:
		case began:
			w.observeLocked(key, 0)
		case r.caughtUp:
			r.HeardAt, heard = now, true
		}
	}
	if heard && now.Sub(w.savedAt) > saveEvery {
		w.saveLocked()
	}
}

// laterLocked runs a job once things have settled, and once more when it is asked for in the meantime.
func (w *Watcher) laterLocked(key string, run func()) {
	if w.closed {
		return
	}
	if j := w.jobs[key]; j != nil {
		j.again = true
		return
	}
	j := &job{}
	w.jobs[key] = j
	w.wg.Go(func() {
		for w.sleep(w.settle()) {
			w.mu.Lock()
			j.again = false
			w.mu.Unlock()
			run()
			w.mu.Lock()
			if !j.again {
				delete(w.jobs, key)
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
		}
	})
}

func (w *Watcher) settle() time.Duration {
	if w.deps.Settle > 0 {
		return w.deps.Settle
	}
	return settleDelay
}

// sleep reports false when the watch ends before d has passed.
func (w *Watcher) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-w.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// insist asks GitHub until ask is done, for a while. A limit is waited out, as nothing else would ask again.
func (w *Watcher) insist(r *repo, ask func(ctx context.Context, cl *github.Client) (done bool, err error)) {
	wait := w.settle()
	for try := 1; ; {
		ctx, cancel := context.WithTimeout(w.ctx, time.Minute)
		cl, err := w.deps.Client(ctx)
		done := false
		if err == nil {
			done, err = ask(ctx, cl)
		}
		cancel()
		if errors.Is(err, errDropped) || w.ctx.Err() != nil {
			return
		}
		w.note(r, err)
		if limited, ok := errors.AsType[*git.RateLimitError](err); ok {
			if !w.sleep(max(time.Until(limited.ResetAt), limitedWait)) {
				return
			}
			continue
		}
		if done || try == jobTries || !w.sleep(wait) {
			return
		}
		try++
		wait *= 2
	}
}

// checksLaterLocked reads the checks of a commit if it is the newest one of an open pull request.
func (w *Watcher) checksLaterLocked(r *repo, sha string) {
	heads := func() (out []*pull) {
		for _, p := range r.Pulls {
			if p.State == stateOpen && p.HeadSHA == sha {
				out = append(out, p)
			}
		}
		return out
	}
	if sha == "" || !w.wantsChecksLocked(r) || len(heads()) == 0 {
		return
	}
	w.laterLocked(fmt.Sprintf("checks %s %s", strings.ToLower(r.Name), sha), func() {
		w.insist(r, func(ctx context.Context, cl *github.Client) (bool, error) {
			if err := w.reserve(); err != nil {
				return false, err
			}
			w.mu.Lock()
			pulls := heads()
			w.mu.Unlock()
			for _, p := range pulls {
				if err := w.readPullChecks(ctx, cl, r, p, w.deps.Owners()); err != nil {
					return false, err
				}
			}
			return true, nil
		})
	})
}

// conflictsLaterLocked asks which open pull requests into base still merge, or into any branch when base is empty.
func (w *Watcher) conflictsLaterLocked(r *repo, base string) {
	if !w.wantsConflictsLocked(r) {
		return
	}
	if base != "" && !r.hasOpenInto(base) {
		return
	}
	w.laterLocked(fmt.Sprintf("conflicts %s %s", strings.ToLower(r.Name), base), func() {
		reads := 0
		w.insist(r, func(ctx context.Context, cl *github.Client) (bool, error) {
			states, err := w.mergeStates(ctx, cl, r.Name, base)
			if err != nil {
				return false, err
			}
			reads++
			settled := true
			err = w.commit(r, w.deps.Owners(), func() []Event {
				var events []Event
				for _, s := range states {
					p := r.Pulls[s.Number]
					if p == nil || p.State != stateOpen || p.HeadSHA != s.HeadRefOid {
						// The delivery that tells of it asks again.
						continue
					}
					switch s.Mergeable {
					case "CONFLICTING":
						events = append(events, p.merges(false)...)
					case "MERGEABLE":
						events = append(events, p.merges(true)...)
					default:
						settled = false
					}
				}
				return events
			})
			// The first answer after a push can still be the one from before it.
			return settled && reads > 1, err
		})
	})
}

func (r *repo) hasOpenInto(base string) bool {
	for _, p := range r.Pulls {
		if p.State == stateOpen && p.BaseBranch == base {
			return true
		}
	}
	return false
}
