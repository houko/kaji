//go:build !js

package prwatch

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func mergeStatus(mergeable *bool, state string) protocol.ChangeRequestSnapshot {
	snap := openSnapshot()
	snap.Mergeable = mergeable
	snap.MergeStateStatus = state
	return snap
}

func TestDescribeUpdateConflictTransitions(t *testing.T) {
	yes, no := true, false
	g := &group{Snapshot: mergeStatus(&yes, "CLEAN").ChangeRequestStatus, SeenActivity: []string{"old"}}
	step := func(next protocol.ChangeRequestSnapshot) string {
		next.ChangeRequestStatus = carryMergeState(g.Snapshot, next.ChangeRequestStatus)
		changes, _ := describeUpdate(g, next)
		g.Snapshot = next.ChangeRequestStatus
		return strings.Join(changes, "\n")
	}
	if got := step(mergeStatus(&no, "DIRTY")); got != "Merge conflict with the base branch appeared on aaa." {
		t.Fatalf("conflict: %q", got)
	}
	// GitHub recomputing (UNKNOWN) is neither a new conflict nor a cleared one, and keeps the conflict for the next read.
	if got := step(mergeStatus(nil, "UNKNOWN")); got != "" {
		t.Fatalf("unknown mergeability: %q", got)
	}
	if !g.Snapshot.HasConflict() {
		t.Fatal("the last known conflict must be kept while mergeability is unknown")
	}
	if got := step(mergeStatus(&yes, "BEHIND")); got != "Merge conflict cleared on aaa.\nBranch is behind the base branch on aaa; update it before merging." {
		t.Fatalf("cleared and behind: %q", got)
	}
	if got := step(mergeStatus(&yes, "BEHIND")); got != "" {
		t.Fatalf("a branch still behind is not news: %q", got)
	}
	if got := step(mergeStatus(&yes, "need_rebase")); got != "" {
		t.Fatalf("GitLab need_rebase after BEHIND is not news: %q", got)
	}
	if got := step(mergeStatus(&yes, "CLEAN")); got != "" {
		t.Fatalf("catching up with the base is not reported: %q", got)
	}
}

func TestWatchesReadThroughTheURLsForge(t *testing.T) {
	home := t.TempDir()
	forge := &fakeForge{snap: openSnapshot()}
	box := &inbox{}
	w, _ := newTestWatches(t, home, forge, box, map[string]bool{"session-a": true})
	var mu sync.Mutex
	var forges []string
	read := w.deps.Read
	w.deps.Read = func(ctx context.Context, f, url string) (protocol.ChangeRequestSnapshot, error) {
		mu.Lock()
		forges = append(forges, f+" "+url)
		mu.Unlock()
		return read(ctx, f, url)
	}
	statuses := make(chan protocol.ChangeRequestStatus, 8)
	w.deps.OnStatus = func(_ string, st protocol.ChangeRequestStatus, _ error) { statuses <- st }
	sub, err := w.Subscribe(context.Background(), "session-a", "https://GitLab.com/Acme/Platform/Rocket/-/merge_requests/7/diffs")
	if err != nil {
		t.Fatal(err)
	}
	const mrURL = "https://gitlab.com/acme/platform/rocket/-/merge_requests/7"
	if sub.URL != mrURL || !sub.Subscribed || !w.Watched(mrURL) {
		t.Fatalf("subscription: %+v", sub)
	}
	if list := w.List(""); len(list) != 1 || list[0].Description != "acme/platform/rocket !7" {
		t.Fatalf("watches: %+v", list)
	}
	no := false
	forge.set(func(s *protocol.ChangeRequestSnapshot) { s.Mergeable = &no; s.MergeStateStatus = "conflict" })
	waitFor(t, "conflict digest", func() bool { return len(box.get("session-a")) == 1 })
	if msg := box.get("session-a")[0]; !strings.Contains(msg, "Merge conflict with the base branch appeared on aaa.") {
		t.Fatalf("digest:\n%s", msg)
	}
	<-statuses
	mu.Lock()
	defer mu.Unlock()
	for _, f := range forges {
		if f != "gitlab "+mrURL {
			t.Fatalf("read through %q", f)
		}
	}
}
