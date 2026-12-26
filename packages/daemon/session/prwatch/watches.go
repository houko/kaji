//go:build !js

// Package prwatch lets sessions watch pull and merge requests (GitHub, GitLab and the Gitea family) for check failures, passing checks, new comments, reviews, approvals, merge conflicts, a branch falling behind its base, and closure, ported from Paseo's agent/change-request-watches. Watches are grouped per PR URL with a persisted status snapshot and seen-activity set; changes observed within a 30 second digest window are batched into one message per watching session, which the session receives after its current turn.
package prwatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DefaultDigestWindow is how long changes to one PR are collected before they are delivered.
const DefaultDigestWindow = 30 * time.Second

// Deps wires the watches to the forge, the poller and the sessions.
type Deps struct {
	HomeDir string
	Poller  *git.ChangeRequestPoller
	// Read fetches one snapshot through the adapter of forge. It may return a snapshot together with a *git.RateLimitError when the read used up the host's quota.
	Read func(ctx context.Context, forge, url string) (protocol.ChangeRequestSnapshot, error)
	// OnStatus, when set, hears every status read of a watched change request (and every failed read, with err set), e.g. to refresh the PR badges of sessions that link it.
	OnStatus func(url string, status protocol.ChangeRequestStatus, err error)
	// IsActive reports whether a session can still receive updates.
	IsActive func(sessionID string) bool
	// Deliver sends a digest to a session; it is queued behind the session's current turn.
	Deliver      func(sessionID, text string) error
	DigestWindow time.Duration
	// Checks reports failed checks, which Deliver does not.
	Checks Checks
	Logf   func(format string, args ...any)
	// OnChange is told, on its own goroutine, that the watch list or a watched PR's state changed and was saved.
	OnChange func()
}

type watcher struct {
	SessionID string    `json:"sessionId"`
	StartedAt time.Time `json:"startedAt"`
	// Own marks a change request that the session or its user opened, which the session is asked to repair.
	Own    bool          `json:"own,omitempty"`
	Checks *checkReports `json:"checks,omitempty"`
}

type group struct {
	Forge        string                       `json:"forge"`
	URL          string                       `json:"url"`
	Snapshot     protocol.ChangeRequestStatus `json:"snapshot"`
	SeenActivity []string                     `json:"seenActivity"`
	Watchers     []watcher                    `json:"watchers"`
	seenSet      map[string]struct{}          `json:"-"`
	// failingHead is the commit whose checks failed, failingSince when the first failure showed.
	failingHead  string
	failingSince time.Time
}

type digest struct {
	dueAt      time.Time
	timer      *time.Timer
	recipients map[string][]string
	order      []string
}

// Watches is the daemon-wide registry of PR watches.
type Watches struct {
	deps    Deps
	file    string
	mu      sync.Mutex
	groups  map[string]*group
	stale   map[string]bool
	windows map[string]*digest
	closed  bool
}

// New creates the registry; call Start to restore persisted watches.
func New(deps Deps) *Watches {
	if deps.DigestWindow <= 0 {
		deps.DigestWindow = DefaultDigestWindow
	}
	if deps.Logf == nil {
		deps.Logf = func(string, ...any) {}
	}
	return &Watches{
		deps:    deps,
		file:    filepath.Join(deps.HomeDir, "change-request-watches.json"),
		groups:  make(map[string]*group),
		stale:   make(map[string]bool),
		windows: make(map[string]*digest),
	}
}

// Start restores persisted watches, dropping closed PRs and sessions that are gone, and resumes polling them.
func (w *Watches) Start() error {
	b, err := os.ReadFile(w.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var stored []group
	if err := json.Unmarshal(b, &stored); err != nil {
		return fmt.Errorf("read %s: %w", w.file, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	pruned := false
	for i := range stored {
		g := stored[i]
		if g.Forge == "" {
			ref, ok := protocol.ParseChangeRequestURL(g.URL)
			if !ok {
				pruned = true
				continue
			}
			g.Forge = ref.Forge
		}
		if g.Snapshot.State != "open" {
			pruned = true
			continue
		}
		var active []watcher
		for _, wt := range g.Watchers {
			if w.deps.IsActive(wt.SessionID) {
				if wt.Checks == nil {
					// An earlier version told it of every failure up to here.
					wt.Checks = knownChecks(g.Snapshot)
				}
				active = append(active, wt)
			}
		}
		pruned = pruned || len(active) != len(g.Watchers)
		if len(active) == 0 {
			continue
		}
		g.Watchers = active
		w.groups[g.URL] = &g
		w.stale[g.URL] = true
		w.observeLocked(g.URL)
	}
	if pruned {
		return w.persistLocked()
	}
	return nil
}

// Close stops pending digests and polling; undelivered digests are dropped as Paseo drops them on shutdown.
func (w *Watches) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	for url, d := range w.windows {
		d.timer.Stop()
		delete(w.windows, url)
	}
	for url := range w.groups {
		w.deps.Poller.Unobserve(pollKey(url), nil)
	}
}

func pollKey(url string) string { return "watch:" + url }

func (w *Watches) observeLocked(url string) {
	if w.deps.Poller.Observed(pollKey(url)) {
		return
	}
	forge := w.groups[url].Forge
	w.deps.Poller.Observe(pollKey(url), git.ChangeRequestHost(url), 0, func(ctx context.Context) error {
		snap, err := w.deps.Read(ctx, forge, url)
		if w.deps.OnStatus != nil {
			w.deps.OnStatus(url, snap.ChangeRequestStatus, err)
		}
		if snap.State == "" {
			w.mu.Lock()
			if _, ok := w.groups[url]; ok {
				w.stale[url] = true
			}
			w.mu.Unlock()
			if err == nil {
				err = errors.New("empty change request snapshot")
			}
			return err
		}
		w.apply(url, snap)
		return err
	})
}

// Subscribe registers sessionID as a watcher of the PR at input and returns its current status. Closed and merged PRs are reported but not watched.
func (w *Watches) Subscribe(ctx context.Context, sessionID, input string) (protocol.ChangeRequestSubscription, error) {
	return w.subscribe(ctx, sessionID, input, false)
}

// SubscribeOwn makes a session watch the change request it opened, or its user in its workspace. Nobody told the session of checks that failed before, so it hears of them too.
func (w *Watches) SubscribeOwn(ctx context.Context, sessionID, input string) error {
	_, err := w.subscribe(ctx, sessionID, input, true)
	return err
}

func (w *Watches) subscribe(ctx context.Context, sessionID, input string, own bool) (protocol.ChangeRequestSubscription, error) {
	if strings.TrimSpace(sessionID) == "" {
		return protocol.ChangeRequestSubscription{}, errors.New("subscribing to a change request requires a session")
	}
	ref, err := resolve(input)
	if err != nil {
		return protocol.ChangeRequestSubscription{}, err
	}
	url := ref.URL
	if !w.deps.IsActive(sessionID) {
		return protocol.ChangeRequestSubscription{}, errors.New("session is no longer active")
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return protocol.ChangeRequestSubscription{}, errors.New("change request watches are closed")
	}
	if g, ok := w.groups[url]; ok {
		defer w.mu.Unlock()
		return w.addWatcherLocked(g, sessionID, w.stale[url], own)
	}
	w.mu.Unlock()

	snap, readErr := w.deps.Read(ctx, ref.Forge, url)
	if snap.State == "" {
		if readErr == nil {
			readErr = errors.New("empty change request snapshot")
		}
		return protocol.ChangeRequestSubscription{}, readErr
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return protocol.ChangeRequestSubscription{}, errors.New("change request watches are closed")
	}
	g, ok := w.groups[url]
	if !ok {
		// The first read is the baseline: activity already on the PR is not reported as new.
		seen := make([]string, 0, len(snap.Activity))
		for _, a := range snap.Activity {
			seen = append(seen, a.ID)
		}
		g = &group{Forge: ref.Forge, URL: url, Snapshot: snap.ChangeRequestStatus, SeenActivity: seen}
	}
	return w.addWatcherLocked(g, sessionID, false, own)
}

func (w *Watches) addWatcherLocked(g *group, sessionID string, stale, own bool) (protocol.ChangeRequestSubscription, error) {
	res := protocol.ChangeRequestSubscription{URL: g.URL, Subscribed: g.Snapshot.State == "open", Stale: stale, ChangeRequestStatus: g.Snapshot}
	if !res.Subscribed {
		return res, nil
	}
	for i := range g.Watchers {
		if wt := &g.Watchers[i]; wt.SessionID == sessionID {
			if !own || wt.Own {
				return res, nil
			}
			wt.Own = true
			return res, w.persistLocked()
		}
	}
	prev := w.groups[g.URL]
	added := watcher{SessionID: sessionID, StartedAt: time.Now().UTC(), Own: own, Checks: &checkReports{}}
	if !own {
		// The session gets the current status in the answer.
		added.Checks = knownChecks(g.Snapshot)
	}
	g.Watchers = append(g.Watchers, added)
	w.groups[g.URL] = g
	if err := w.persistLocked(); err != nil {
		g.Watchers = g.Watchers[:len(g.Watchers)-1]
		if prev == nil {
			delete(w.groups, g.URL)
		}
		return protocol.ChangeRequestSubscription{}, err
	}
	w.observeLocked(g.URL)
	return res, nil
}

// Unsubscribe removes sessionID's watch of the PR at input and discards its unsent updates.
func (w *Watches) Unsubscribe(sessionID, input string) (protocol.ChangeRequestUnsubscription, error) {
	ref, err := resolve(input)
	url := ref.URL
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		if _, ok := w.groups[strings.TrimSpace(input)]; !ok {
			return protocol.ChangeRequestUnsubscription{}, err
		}
		url = strings.TrimSpace(input)
	}
	removed := w.withdrawLocked(sessionID, func(u string) bool { return u == url })
	if g, ok := w.groups[url]; ok {
		before := len(g.Watchers)
		g.Watchers = removeWatcher(g.Watchers, sessionID)
		if len(g.Watchers) != before {
			removed = true
			w.dropIfEmptyLocked(g)
			if err := w.persistLocked(); err != nil {
				return protocol.ChangeRequestUnsubscription{}, err
			}
		}
	}
	return protocol.ChangeRequestUnsubscription{URL: url, Removed: removed}, nil
}

// Archive removes every watch and pending update of a session that was archived or deleted.
func (w *Watches) Archive(sessionID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.withdrawLocked(sessionID, func(string) bool { return true })
	changed := false
	for _, g := range w.groups {
		before := len(g.Watchers)
		g.Watchers = removeWatcher(g.Watchers, sessionID)
		if len(g.Watchers) != before {
			changed = true
			w.dropIfEmptyLocked(g)
		}
	}
	if changed {
		if err := w.persistLocked(); err != nil {
			w.deps.Logf("prwatch: persist after archiving %s: %v", sessionID, err)
		}
	}
}

// List returns the watches of sessionID, or every watch when sessionID is empty.
func (w *Watches) List(sessionID string) []protocol.ChangeRequestWatch {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []protocol.ChangeRequestWatch
	for _, g := range w.groups {
		for _, wt := range g.Watchers {
			if sessionID != "" && wt.SessionID != sessionID {
				continue
			}
			out = append(out, protocol.ChangeRequestWatch{
				URL:         g.URL,
				Description: git.DescribeChangeRequest(g.URL),
				SessionID:   wt.SessionID,
				StartedAt:   wt.StartedAt,
				State:       g.Snapshot.State,
				ChecksState: g.Snapshot.ChecksState,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].URL != out[j].URL {
			return out[i].URL < out[j].URL
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

// Watched reports whether any session watches the change request at canonical, so its status already arrives through OnStatus.
func (w *Watches) Watched(canonical string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.groups[canonical]
	return ok
}

// resolve canonicalizes a GitHub pull request, GitLab merge request or Gitea-family pull request URL; its route decides the forge.
func resolve(input string) (protocol.ChangeRequestRef, error) {
	ref, ok := protocol.ParseChangeRequestURL(input)
	if !ok {
		return protocol.ChangeRequestRef{}, errors.New("enter a pull request or merge request URL")
	}
	return ref, nil
}

func removeWatcher(list []watcher, sessionID string) []watcher {
	out := list[:0]
	for _, wt := range list {
		if wt.SessionID != sessionID {
			out = append(out, wt)
		}
	}
	return out
}

func (w *Watches) dropIfEmptyLocked(g *group) {
	if len(g.Watchers) > 0 {
		return
	}
	delete(w.groups, g.URL)
	delete(w.stale, g.URL)
	w.deps.Poller.Unobserve(pollKey(g.URL), nil)
}

// withdrawLocked removes sessionID from pending digests of URLs that match and reports whether any were removed.
func (w *Watches) withdrawLocked(sessionID string, matches func(string) bool) bool {
	removed := false
	for url, d := range w.windows {
		if _, ok := d.recipients[sessionID]; !ok || !matches(url) {
			continue
		}
		delete(d.recipients, sessionID)
		removed = true
		if len(d.recipients) == 0 {
			d.timer.Stop()
			delete(w.windows, url)
		}
	}
	return removed
}

// describeUpdate lists what changed between the stored status and next, except for failed checks, which followChecksLocked reports: checks turning green, a merge conflict appearing or clearing, the branch falling behind its base, unseen activity, and closure.
func describeUpdate(g *group, next protocol.ChangeRequestSnapshot) ([]string, []string) {
	if g.seenSet == nil && len(g.SeenActivity) > 0 {
		g.seenSet = make(map[string]struct{}, len(g.SeenActivity))
		for _, id := range g.SeenActivity {
			g.seenSet[id] = struct{}{}
		}
	}
	changes, seen := diffStatusWithSet(g.Snapshot, g.SeenActivity, g.seenSet, next)
	var texts []string
	for _, c := range changes {
		if !c.failure {
			texts = append(texts, c.text)
		}
	}
	return texts, seen
}

// statusChange is one difference between two reads of a change request; kind is the PR trigger change it counts as (protocol.PRChangeCI, PRChangeReview or PRChangeMerged), or "" for changes only "any" waits for.
type statusChange struct {
	kind string
	text string
	// failure marks a check that failed.
	failure bool
}

// diffStatus is the status diff shared by session watches and schedule PR triggers: it compares the previous status and seen activity with next and returns the changes plus the updated seen activity.
func diffStatus(prev protocol.ChangeRequestStatus, seenActivity []string, next protocol.ChangeRequestSnapshot) ([]statusChange, []string) {
	return diffStatusWithSet(prev, seenActivity, nil, next)
}

func diffStatusWithSet(prev protocol.ChangeRequestStatus, seenActivity []string, seen map[string]struct{}, next protocol.ChangeRequestSnapshot) ([]statusChange, []string) {
	var failed map[string]struct{}
	failedBuilt := false
	var changes []statusChange
	add := func(kind, text string) { changes = append(changes, statusChange{kind: kind, text: text}) }
	for _, c := range next.Checks {
		if c.State != "failed" {
			continue
		}
		if next.HeadSha == prev.HeadSha {
			if !failedBuilt {
				failedBuilt = true
				if len(prev.Checks) > 0 {
					failed = make(map[string]struct{})
					for _, pc := range prev.Checks {
						if pc.State == "failed" {
							failed[pc.ID] = struct{}{}
						}
					}
				}
			}
			if _, ok := failed[c.ID]; ok {
				continue
			}
		}
		line := fmt.Sprintf("Check failed on %s: %q", next.HeadSha, c.Name)
		if c.URL != "" {
			line += " (" + c.URL + ")"
		}
		changes = append(changes, statusChange{kind: protocol.PRChangeCI, text: line, failure: true})
	}
	if next.ChecksState == "passed" && (prev.ChecksState != "passed" || prev.HeadSha != next.HeadSha) {
		add(protocol.PRChangeCI, fmt.Sprintf("Checks passed on %s.", next.HeadSha))
	}
	if next.State == "open" {
		switch {
		case next.HasConflict() && !prev.HasConflict():
			add("", fmt.Sprintf("Merge conflict with the base branch appeared on %s.", next.HeadSha))
		case prev.HasConflict() && next.Mergeable != nil && !next.HasConflict():
			// A conflict only clears once the forge has computed mergeability again; an unknown state keeps it.
			add("", fmt.Sprintf("Merge conflict cleared on %s.", next.HeadSha))
		}
		if next.BehindBase() && !prev.BehindBase() {
			add("", fmt.Sprintf("Branch is behind the base branch on %s; update it before merging.", next.HeadSha))
		}
	}
	seenList := seenActivity
	// Fast path: in steady-state polling, next.Activity begins with the exact seenActivity prefix in order.
	// Skip matching leading entries without any hash map lookup or map construction.
	prefix := 0
	limit := min(len(next.Activity), len(seenActivity))
	for prefix < limit && next.Activity[prefix].ID == seenActivity[prefix] {
		prefix++
	}
	if prefix < len(next.Activity) {
		if seen == nil && len(seenActivity) > 0 {
			seen = make(map[string]struct{}, len(seenActivity))
			for _, id := range seenActivity {
				seen[id] = struct{}{}
			}
		}
		var addedSeen map[string]struct{}
		for i := prefix; i < len(next.Activity); i++ {
			a := &next.Activity[i]
			if _, ok := seen[a.ID]; ok {
				continue
			}
			if _, ok := addedSeen[a.ID]; ok {
				continue
			}
			msg := a.Message
			if msg == "" {
				msg = fmt.Sprintf("New %s: %s", a.Kind, a.URL)
			}
			add(protocol.PRChangeReview, msg)
			if addedSeen == nil {
				addedSeen = make(map[string]struct{})
				seenList = make([]string, len(seenActivity), len(seenActivity)+4)
				copy(seenList, seenActivity)
			}
			addedSeen[a.ID] = struct{}{}
			seenList = append(seenList, a.ID)
		}
	}
	if next.State != "open" {
		kind := ""
		if next.State == "merged" {
			kind = protocol.PRChangeMerged
		}
		add(kind, fmt.Sprintf("Change request %s.", next.State))
	}
	return changes, seenList
}

func changeRequestStatusEqual(a, b protocol.ChangeRequestStatus) bool {
	if a.State != b.State || a.HeadSha != b.HeadSha || a.ChecksState != b.ChecksState ||
		a.ReviewDecision != b.ReviewDecision || a.MergeStateStatus != b.MergeStateStatus ||
		a.UnresolvedThreads != b.UnresolvedThreads {
		return false
	}
	if (a.Mergeable == nil) != (b.Mergeable == nil) {
		return false
	}
	if a.Mergeable != nil && *a.Mergeable != *b.Mergeable {
		return false
	}
	return slices.Equal(a.Checks, b.Checks)
}

// carryMergeState keeps the last known mergeability while the forge recomputes it (GitHub UNKNOWN, GitLab checking), so a conflict that clears after a recompute is still reported as cleared.
func carryMergeState(prev, next protocol.ChangeRequestStatus) protocol.ChangeRequestStatus {
	if next.Mergeable == nil && prev.Mergeable != nil {
		next.Mergeable = prev.Mergeable
		next.MergeStateStatus = prev.MergeStateStatus
	}
	return next
}

func (w *Watches) apply(url string, snap protocol.ChangeRequestSnapshot) {
	w.mu.Lock()
	defer w.mu.Unlock()
	g, ok := w.groups[url]
	if !ok || w.closed {
		return
	}
	w.stale[url] = false
	defer func() { w.followChecksLocked(g, time.Now()) }()
	snap.ChangeRequestStatus = carryMergeState(g.Snapshot, snap.ChangeRequestStatus)
	changes, seen := describeUpdate(g, snap)
	if len(changes) == 0 {
		if !changeRequestStatusEqual(g.Snapshot, snap.ChangeRequestStatus) {
			g.Snapshot = snap.ChangeRequestStatus
			if err := w.persistLocked(); err != nil {
				w.deps.Logf("prwatch: persist %s: %v", url, err)
			}
		}
		return
	}
	recipients := append([]watcher(nil), g.Watchers...)
	oldSeenLen := len(g.SeenActivity)
	g.Snapshot = snap.ChangeRequestStatus
	g.SeenActivity = seen
	if g.seenSet != nil {
		for _, id := range seen[oldSeenLen:] {
			g.seenSet[id] = struct{}{}
		}
	}
	if snap.State != "open" {
		g.Watchers = nil
		w.dropIfEmptyLocked(g)
	}
	if err := w.persistLocked(); err != nil {
		w.deps.Logf("prwatch: persist %s: %v", url, err)
	}
	w.recordLocked(url, recipients, changes, time.Now())
}

func (w *Watches) recordLocked(url string, recipients []watcher, changes []string, at time.Time) {
	d := w.windows[url]
	if d != nil && !at.Before(d.dueAt) {
		w.handOffLocked(url, d)
		d = nil
	}
	if d == nil {
		d = &digest{dueAt: at.Add(w.deps.DigestWindow), recipients: make(map[string][]string)}
		pending := d
		d.timer = time.AfterFunc(w.deps.DigestWindow, func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.handOffLocked(url, pending)
		})
		w.windows[url] = d
	}
	for _, r := range recipients {
		if _, ok := d.recipients[r.SessionID]; !ok {
			d.order = append(d.order, r.SessionID)
		}
		d.recipients[r.SessionID] = append(d.recipients[r.SessionID], changes...)
	}
}

func (w *Watches) handOffLocked(url string, d *digest) {
	if w.windows[url] != d {
		return
	}
	delete(w.windows, url)
	d.timer.Stop()
	for _, sessionID := range d.order {
		events, ok := d.recipients[sessionID]
		if !ok {
			continue
		}
		text := strings.Join(append([]string{digestTitle + url}, events...), "\n")
		go func(id, msg string) {
			if err := w.deps.Deliver(id, msg); err != nil {
				w.deps.Logf("prwatch: deliver update for %s to %s: %v", url, id, err)
			}
		}(sessionID, text)
	}
}

// digestTitle opens every digest.
const digestTitle = "Kaji change request update for "

// IsDigest reports whether a prompt is a digest of this package and not something the user wrote.
func IsDigest(text string) bool { return strings.HasPrefix(text, digestTitle) }

func (w *Watches) persistLocked() error {
	list := make([]group, 0, len(w.groups))
	for _, g := range w.groups {
		if len(g.Watchers) > 0 {
			list = append(list, *g)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].URL < list[j].URL })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(w.file), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(w.file), ".change-request-watches-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), w.file); err != nil {
		return err
	}
	if w.deps.OnChange != nil {
		go w.deps.OnChange()
	}
	return nil
}
