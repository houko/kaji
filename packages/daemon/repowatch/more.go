//go:build !js

package repowatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	commentPageSize = 100
	// maxComments and maxCommentText bound what one event says of a review.
	maxComments    = 20
	maxCommentText = 300
)

// readMore looks at what the list of pull requests does not say: new reviews and comments, and which pull requests are behind their base branch. Like the checks, a sign-in without access to these can still read the pull requests.
func (w *Watcher) readMore(ctx context.Context, cl *github.Client, r *repo, owners []Owner) error {
	if time.Now().Before(r.moreAfter) {
		return nil
	}
	err := w.readComments(ctx, cl, r, owners)
	if err == nil {
		_, err = w.readBehind(ctx, cl, r, "", owners)
	}
	if err == nil {
		return nil
	}
	if _, limited := errors.AsType[*git.RateLimitError](err); limited || errors.Is(err, errDropped) || ctx.Err() != nil {
		return err
	}
	w.deps.Logf("pull request events: reviews and base branches of %s: %v", r.Name, err)
	r.moreAfter = time.Now().Add(checksRetry)
	return nil
}

func (w *Watcher) wantsLocked(r *repo, event string) bool {
	return slices.Contains(w.cfg.Events(r.Name), event)
}

// found is a comment with the ID that tells whether it is new.
type found struct {
	id     int64
	number int
	protocol.HookReviewComment
}

// readComments reports the new reviews and comments on the code, those of one pull request together. A review arrives as a review and a comment for each line, all at the same time.
func (w *Watcher) readComments(ctx context.Context, cl *github.Client, r *repo, owners []Owner) (err error) {
	w.mu.Lock()
	wanted, etag := w.wantsLocked(r, protocol.HookPRReviewComment), r.CommentsETag
	w.mu.Unlock()
	if !wanted {
		return nil
	}
	var list []*github.PullRequestComment
	resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/pulls/comments?sort=created&direction=desc&per_page=%d", r.Name, commentPageSize), etag, &list)
	if err != nil {
		return err
	}
	asked := time.Now()
	if d, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		asked = d
	}
	var news []found
	for _, c := range list {
		at := c.GetPullRequestURL()
		number, err := strconv.Atoi(at[strings.LastIndexByte(at, '/')+1:])
		if err != nil {
			continue
		}
		news = append(news, found{c.GetID(), number, protocol.HookReviewComment{Author: c.GetUser().GetLogin(), Text: w.beginning(c.GetBody()), Path: c.GetPath(), Line: c.GetLine(), URL: webURL(c.GetHTMLURL()), At: c.GetCreatedAt().Time}})
	}

	type due struct {
		p      *pull
		number int
		of     time.Time
		etag   string
	}
	var reviews []due
	w.mu.Lock()
	since := r.CommentsSince
	if since.IsZero() {
		// What was said before the watch is not reported.
		since = asked.Add(-deliveryAge)
		if r.Since.After(since) {
			since = r.Since
		}
	}
	for _, p := range r.Pulls {
		// A review is an update of its pull request. Within the second of the last read there can be another one.
		updated := !p.UpdatedAt.Before(since) && (!p.UpdatedAt.Equal(p.ReviewsOf) || !p.UpdatedAt.Before(p.ReviewsAt))
		if p.State == stateOpen && (p.reviewed || updated) {
			reviews = append(reviews, due{p, p.Number, p.UpdatedAt, p.ReviewsETag})
		}
	}
	// The next read has the rest.
	slices.SortFunc(reviews, func(a, b due) int { return cmp.Or(a.of.Compare(b.of), cmp.Compare(a.number, b.number)) })
	reviews = reviews[:min(len(reviews), checksPerRead)]
	for _, d := range reviews {
		if d.p.reviewed {
			d.p.reviewed = false
			defer func() {
				if err != nil {
					w.mu.Lock()
					d.p.reviewed = true
					w.mu.Unlock()
				}
			}()
		}
	}
	w.mu.Unlock()

	var given []found
	for i, d := range reviews {
		list, tag, err := w.reviews(ctx, cl, r.Name, d.number, d.etag)
		if err != nil {
			return err
		}
		reviews[i].etag = tag
		for _, v := range list {
			verdict := strings.ToLower(v.GetState())
			// A review without words only holds comments on the code.
			if verdict == "approved" || verdict == "changes_requested" || verdict == "commented" && strings.TrimSpace(v.GetBody()) != "" {
				given = append(given, found{v.GetID(), d.number, protocol.HookReviewComment{Author: v.GetUser().GetLogin(), Verdict: verdict, Text: w.beginning(v.GetBody()), URL: webURL(v.GetHTMLURL()), At: v.GetSubmittedAt().Time}})
			}
		}
	}
	return w.commit(r, owners, func() []Event {
		if r.CommentsSince.IsZero() {
			r.CommentsSince, w.savedAt = since, time.Time{}
		}
		if !same {
			r.CommentsETag = resp.Header.Get("ETag")
		}
		said := map[int][]protocol.HookReviewComment{}
		last := r.LastComment
		for _, c := range news {
			if c.id > r.LastComment && !c.At.Before(since) {
				said[c.number] = append(said[c.number], c.HookReviewComment)
			}
			last = max(last, c.id)
		}
		r.LastComment = last
		newest := map[int]int64{}
		for _, v := range given {
			if p := r.Pulls[v.number]; p != nil && v.id > p.LastReview && !v.At.Before(since) {
				said[v.number] = append(said[v.number], v.HookReviewComment)
			}
			newest[v.number] = max(newest[v.number], v.id)
		}
		for _, d := range reviews {
			d.p.LastReview = max(d.p.LastReview, newest[d.number])
			d.p.ReviewsOf, d.p.ReviewsAt, d.p.ReviewsETag = d.of, asked, d.etag
		}
		var events []Event
		for _, number := range slices.Sorted(maps.Keys(said)) {
			p, list := r.Pulls[number], said[number]
			if p == nil || p.State != stateOpen {
				continue
			}
			slices.SortStableFunc(list, func(a, b protocol.HookReviewComment) int { return a.At.Compare(b.At) })
			ev := Event{Type: protocol.HookPRReviewComment, PullRequest: p.HookPullRequest}
			ev.PullRequest.Comments = list[max(0, len(list)-maxComments):]
			events = append(events, ev)
		}
		return events
	})
}

// reviews lists the reviews of a pull request, the oldest first, or nothing when they are those of etag. It returns no ETag when there is more than one page.
func (w *Watcher) reviews(ctx context.Context, cl *github.Client, repo string, number int, etag string) (out []*github.PullRequestReview, newTag string, err error) {
	for page := 1; page <= maxPages; page++ {
		var list []*github.PullRequestReview
		resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=%d&page=%d", repo, number, commentPageSize, page), etag, &list)
		if err != nil || same {
			return nil, etag, err
		}
		out = append(out, list...)
		if len(list) < commentPageSize {
			if page == 1 {
				newTag = resp.Header.Get("ETag")
			}
			break
		}
		etag = ""
	}
	return out, newTag, nil
}

// beginning is the start of a text in one line, without secrets.
func (w *Watcher) beginning(text string) string {
	r := []rune(strings.Join(strings.Fields(w.deps.Redact(text)), " "))
	if len(r) > maxCommentText {
		return string(r[:maxCommentText]) + "…"
	}
	return string(r)
}

// readBehind compares the open pull requests into base, or into any branch when it is empty, with the newest commit there. One that is behind stays so until it is pushed to, so a busy base branch costs a comparison only for those that were up to date. It reports whether some are left for the next time.
func (w *Watcher) readBehind(ctx context.Context, cl *github.Client, r *repo, base string, owners []Owner) (more bool, err error) {
	bases := map[string]bool{}
	w.mu.Lock()
	if w.wantsLocked(r, protocol.HookPRBehind) {
		for _, p := range r.Pulls {
			if p.comparable(base) {
				bases[p.BaseBranch] = true
			}
		}
	}
	w.mu.Unlock()
	left := checksPerRead
	for _, name := range slices.Sorted(maps.Keys(bases)) {
		w.mu.Lock()
		known := r.Tips[name]
		w.mu.Unlock()
		var ref github.Reference
		resp, same, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/git/ref/heads/%s", r.Name, (&url.URL{Path: name}).EscapedPath()), known.ETag, &ref)
		if err != nil {
			return false, err
		}
		tip := known.SHA
		if !same {
			tip = ref.GetObject().GetSHA()
		}
		type due struct {
			p    *pull
			head string
		}
		var list []due
		err = w.commit(r, owners, func() []Event {
			if !same {
				if r.Tips == nil {
					r.Tips = map[string]branchTip{}
				}
				r.Tips[name] = branchTip{tip, resp.Header.Get("ETag")}
			}
			for _, p := range r.Pulls {
				if p.comparable(name) && (p.ComparedHead != p.HeadSHA || p.ComparedTip != tip && !*p.Behind) {
					list = append(list, due{p, p.HeadSHA})
				}
			}
			return nil
		})
		if err != nil {
			return false, err
		}
		slices.SortFunc(list, func(a, b due) int { return strings.Compare(a.head, b.head) })
		for _, d := range list {
			if left == 0 {
				return true, nil
			}
			left--
			var diff github.CommitsComparison
			// The first page has the changed files, which can be large.
			if _, _, err := w.get(ctx, cl, fmt.Sprintf("repos/%s/compare/%s...%s?per_page=1&page=2", r.Name, url.PathEscape(tip), url.PathEscape(d.head)), "", &diff); err != nil {
				return false, err
			}
			if err := w.commit(r, owners, func() []Event {
				if d.p.HeadSHA != d.head {
					return nil
				}
				d.p.ComparedHead, d.p.ComparedTip = d.head, tip
				return d.p.lacks(diff.GetBehindBy())
			}); err != nil {
				return false, err
			}
		}
	}
	return false, nil
}

// comparable says whether p is open into base and was touched lately.
func (p *pull) comparable(base string) bool {
	return p.State == stateOpen && p.HeadSHA != "" && p.BaseBranch != "" && (base == "" || p.BaseBranch == base) && time.Since(p.UpdatedAt) < checkedFor
}

// lacks takes over how many commits of the base branch p does not have, and reports the first ones since it was up to date.
func (p *pull) lacks(commits int) []Event {
	before, now := p.Behind, commits > 0
	p.Behind = &now
	if !now || before == nil || *before {
		return nil
	}
	ev := Event{Type: protocol.HookPRBehind, PullRequest: p.HookPullRequest}
	ev.PullRequest.BehindBy = commits
	return []Event{ev}
}

// commentsLaterLocked reads the comments, and the reviews of the pull request number unless it is 0.
func (w *Watcher) commentsLaterLocked(r *repo, number int) {
	if !w.wantsLocked(r, protocol.HookPRReviewComment) {
		return
	}
	if p := r.Pulls[number]; p != nil {
		p.reviewed = true
	}
	w.laterLocked("comments "+strings.ToLower(r.Name), func() {
		w.insist(r, func(ctx context.Context, cl *github.Client) (bool, error) {
			if err := w.reserve(); err != nil {
				return false, err
			}
			return true, w.readComments(ctx, cl, r, w.deps.Owners())
		})
	})
}

// behindLaterLocked compares the open pull requests into base with it.
func (w *Watcher) behindLaterLocked(r *repo, base string) {
	if !w.wantsLocked(r, protocol.HookPRBehind) || !r.hasOpenInto(base) {
		return
	}
	w.laterLocked(fmt.Sprintf("behind %s %s", strings.ToLower(r.Name), base), func() {
		w.insist(r, func(ctx context.Context, cl *github.Client) (bool, error) {
			if err := w.reserve(); err != nil {
				return false, err
			}
			more, err := w.readBehind(ctx, cl, r, base, w.deps.Owners())
			return err == nil && !more, err
		})
	})
}
