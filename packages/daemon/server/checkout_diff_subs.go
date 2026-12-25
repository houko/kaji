//go:build !js

package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffFallbackInterval recomputes subscribed diffs even without a file event, because fsnotify watches only workspace roots and .git, not nested directories (Paseo's checkout-diff-manager keeps a fallback refresh for the same reason).
const diffFallbackInterval = 15 * time.Second

// checkoutDiffSub is one client's live diff subscription.
type checkoutDiffSub struct {
	id      string
	client  *wsClient
	root    string
	req     protocol.CheckoutDiffSubscribeRequest
	lastSig [sha256.Size]byte
	running bool
}

// checkoutDiffSubs tracks live diff subscriptions. Its zero value is ready to use.
type checkoutDiffSubs struct {
	mu      sync.Mutex
	byID    map[string]*checkoutDiffSub
	ticking bool
}

type diffRequestKey struct {
	cwd              string
	mode             protocol.CheckoutDiffMode
	baseRef          string
	ignoreWhitespace bool
	fromRef          string
	toRef            string
}

func diffKeyFor(req protocol.CheckoutDiffSubscribeRequest) diffRequestKey {
	return diffRequestKey{
		cwd:              req.Cwd,
		mode:             req.Mode,
		baseRef:          req.BaseRef,
		ignoreWhitespace: req.IgnoreWhitespace,
		fromRef:          req.FromRef,
		toRef:            req.ToRef,
	}
}

func diffSignature(resp protocol.CheckoutDiffResponse) [sha256.Size]byte {
	h := sha256.New()
	_ = json.NewEncoder(h).Encode(resp)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return sum
}

func absRoot(cwd string) string {
	if abs, err := filepath.Abs(cwd); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(cwd)
}

func (d *Daemon) computeSubscribedDiff(ctx context.Context, req protocol.CheckoutDiffSubscribeRequest) (protocol.CheckoutDiffResponse, error) {
	return d.git.DiffWithOptions(ctx, req.Cwd, git.DiffOptions{Mode: req.Mode, BaseRef: req.BaseRef, IgnoreWhitespace: req.IgnoreWhitespace, FromRef: req.FromRef, ToRef: req.ToRef})
}

// answer is what the subscriber is sent of its diff.
func (s *checkoutDiffSub) answer(diff protocol.CheckoutDiffResponse) protocol.CheckoutDiffResponse {
	if s.req.ChangesOnly {
		diff.Files = nil
	}
	return diff
}

// subscribeCheckoutDiff registers a subscription, returns the initial diff, and starts watching its checkout.
func (d *Daemon) subscribeCheckoutDiff(ctx context.Context, client *wsClient, req protocol.CheckoutDiffSubscribeRequest) (protocol.CheckoutDiffSubscribeResponse, error) {
	if req.Cwd == "" {
		return protocol.CheckoutDiffSubscribeResponse{}, errors.New("cwd is required")
	}
	if req.SubscriptionID == "" {
		req.SubscriptionID = "diff-" + uuid.NewString()[:8]
	}
	reg := &d.diffSubs
	reg.mu.Lock()
	if reg.byID == nil {
		reg.byID = make(map[string]*checkoutDiffSub)
	}
	if s, ok := reg.byID[req.SubscriptionID]; ok && s.client != client {
		reg.mu.Unlock()
		return protocol.CheckoutDiffSubscribeResponse{}, errors.New("subscription id is in use")
	}
	count := 0
	for _, s := range reg.byID {
		if s.client == client && s.id != req.SubscriptionID {
			count++
		}
	}
	reg.mu.Unlock()
	if count >= protocol.MaxCheckoutDiffSubscriptionsPerClient {
		return protocol.CheckoutDiffSubscribeResponse{}, errors.New("too many diff subscriptions")
	}

	diff, err := d.computeSubscribedDiff(ctx, req)
	if err != nil {
		return protocol.CheckoutDiffSubscribeResponse{}, err
	}
	sub := &checkoutDiffSub{id: req.SubscriptionID, client: client, root: absRoot(req.Cwd), req: req, lastSig: diffSignature(diff)}
	reg.mu.Lock()
	reg.byID[sub.id] = sub
	startTicker := !reg.ticking
	reg.ticking = true
	reg.mu.Unlock()
	if d.watcher != nil {
		d.watcher.Watch(req.Cwd)
	}
	if startTicker {
		go d.runDiffFallbackRefresh()
	}
	return protocol.CheckoutDiffSubscribeResponse{SubscriptionID: sub.id, Diff: sub.answer(diff)}, nil
}

func (d *Daemon) unsubscribeCheckoutDiff(client *wsClient, id string) bool {
	reg := &d.diffSubs
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if s, ok := reg.byID[id]; ok && s.client == client {
		delete(reg.byID, id)
		return true
	}
	return false
}

// refreshCheckoutDiffs recomputes the subscriptions whose checkout is root (all of them when root is empty) and pushes the ones that changed. Subscriptions of closed clients are dropped.
func (d *Daemon) refreshCheckoutDiffs(root string) {
	reg := &d.diffSubs
	reg.mu.Lock()
	var due []*checkoutDiffSub
	for id, s := range reg.byID {
		s.client.mu.Lock()
		closed := s.client.closed
		s.client.mu.Unlock()
		if closed {
			delete(reg.byID, id)
			continue
		}
		if s.running || (root != "" && s.root != root) {
			continue
		}
		s.running = true
		due = append(due, s)
	}
	reg.mu.Unlock()

	// Group identical diff requests so N clients watching the same checkout compute git diff and its hash once.
	type diffResult struct {
		diff protocol.CheckoutDiffResponse
		sig  [sha256.Size]byte
		err  error
	}
	computed := make(map[diffRequestKey]diffResult, len(due))
	for _, s := range due {
		key := diffKeyFor(s.req)
		res, ok := computed[key]
		if !ok {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			diff, err := d.computeSubscribedDiff(ctx, s.req)
			cancel()
			res = diffResult{diff: diff, err: err}
			if err == nil {
				res.sig = diffSignature(diff)
			}
			computed[key] = res
		}
		reg.mu.Lock()
		s.running = false
		_, live := reg.byID[s.id]
		changed := false
		if res.err == nil && live && res.sig != s.lastSig {
			s.lastSig = res.sig
			changed = true
		}
		reg.mu.Unlock()
		if changed {
			d.sendSessionReply(s.client, protocol.MsgCheckoutDiffUpdateEvent, "", protocol.CheckoutDiffUpdate{SubscriptionID: s.id, Diff: s.answer(res.diff)}, nil)
		}
	}
}

// runDiffFallbackRefresh refreshes every subscription periodically and exits once none remain.
func (d *Daemon) runDiffFallbackRefresh() {
	t := time.NewTicker(diffFallbackInterval)
	defer t.Stop()
	for range t.C {
		d.mu.RLock()
		closed := d.closed
		d.mu.RUnlock()
		if !closed {
			d.refreshCheckoutDiffs("")
		}
		reg := &d.diffSubs
		reg.mu.Lock()
		empty := closed || len(reg.byID) == 0
		if empty {
			reg.ticking = false
		}
		reg.mu.Unlock()
		if empty {
			return
		}
	}
}
