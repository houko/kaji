//go:build !js

package prwatch

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TriggerDeps wires schedule PR triggers to the forge, the shared poller, persistence and the schedule runner.
type TriggerDeps struct {
	Poller *git.ChangeRequestPoller
	// Read fetches one snapshot through the adapter of forge, as Deps.Read.
	Read func(ctx context.Context, forge, url string) (protocol.ChangeRequestSnapshot, error)
	// Load, Save and Delete persist each trigger's last seen state (JSON), so changes made while the daemon was down are still noticed.
	Load   func(ownerID string) ([]byte, bool, error)
	Save   func(ownerID string, data []byte) error
	Delete func(ownerID string) error
	// Fire starts the owner's run for a matching change; it is called on the poller's goroutine.
	Fire func(ownerID string, ev protocol.ScheduleRunTrigger)
	Logf func(format string, args ...any)
}

// triggerState is what one trigger persists: its rule and the status it last saw. Baselined is false until the first read, which only records the current state, so a trigger never fires for changes made before it was set.
type triggerState struct {
	URL          string                       `json:"url"`
	Forge        string                       `json:"forge"`
	Change       string                       `json:"change"`
	Baselined    bool                         `json:"baselined"`
	Snapshot     protocol.ChangeRequestStatus `json:"snapshot"`
	SeenActivity []string                     `json:"seenActivity"`
}

// Triggers fires schedules whose PR trigger watches a change request (Cindy's prTrigger): each one polls its change request through the shared poller and diffs reads with the status diff session watches use, firing when the chosen kind of change appears. It implements schedule.PRTriggers.
type Triggers struct {
	deps    TriggerDeps
	mu      sync.Mutex
	entries map[string]*triggerState
	closed  bool
}

// NewTriggers creates the trigger registry; triggers are armed through Set.
func NewTriggers(deps TriggerDeps) *Triggers {
	if deps.Logf == nil {
		deps.Logf = func(string, ...any) {}
	}
	return &Triggers{deps: deps, entries: make(map[string]*triggerState)}
}

func triggerPollKey(ownerID string) string { return "schedule-pr:" + ownerID }

// Set arms ownerID's trigger on the change request at url. Setting the same URL and change again keeps the trigger as it is; a new URL starts from a fresh baseline.
func (t *Triggers) Set(ownerID, url, change string) {
	ref, ok := protocol.ParseChangeRequestURL(url)
	if !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	if cur, ok := t.entries[ownerID]; ok && cur.URL == ref.URL && cur.Change == change {
		return
	}
	st := &triggerState{URL: ref.URL, Forge: ref.Forge, Change: change}
	if raw, ok, err := t.deps.Load(ownerID); err == nil && ok {
		var saved triggerState
		if json.Unmarshal(raw, &saved) == nil && saved.URL == ref.URL {
			saved.Change = change
			st = &saved
		}
	}
	t.entries[ownerID] = st
	t.persistLocked(ownerID, st)
	t.deps.Poller.Unobserve(triggerPollKey(ownerID), nil)
	if st.Baselined && st.Snapshot.State != "" && st.Snapshot.State != "open" {
		// A closed or merged change request has nothing left to report.
		return
	}
	t.deps.Poller.Observe(triggerPollKey(ownerID), git.ChangeRequestHost(st.URL), 0, func(ctx context.Context) error {
		snap, err := t.deps.Read(ctx, st.Forge, st.URL)
		if snap.State == "" {
			if err == nil {
				err = errors.New("empty change request snapshot")
			}
			return err
		}
		t.apply(ownerID, st, snap)
		return err
	})
}

// Remove disarms ownerID's trigger and forgets what it saw.
func (t *Triggers) Remove(ownerID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.entries[ownerID]; !ok {
		return
	}
	delete(t.entries, ownerID)
	t.deps.Poller.Unobserve(triggerPollKey(ownerID), nil)
	if err := t.deps.Delete(ownerID); err != nil {
		t.deps.Logf("prwatch: forget trigger %s: %v", ownerID, err)
	}
}

// Close stops polling; the persisted state stays for the next start.
func (t *Triggers) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	for id := range t.entries {
		t.deps.Poller.Unobserve(triggerPollKey(id), nil)
	}
}

func (t *Triggers) persistLocked(ownerID string, st *triggerState) {
	b, err := json.Marshal(st)
	if err == nil {
		err = t.deps.Save(ownerID, b)
	}
	if err != nil {
		t.deps.Logf("prwatch: persist trigger %s: %v", ownerID, err)
	}
}

// apply diffs one read against the trigger's state and fires the owner when a change of the chosen kind appeared.
func (t *Triggers) apply(ownerID string, st *triggerState, snap protocol.ChangeRequestSnapshot) {
	t.mu.Lock()
	if t.closed || t.entries[ownerID] != st {
		// Removed or re-armed meanwhile.
		t.mu.Unlock()
		return
	}
	snap.ChangeRequestStatus = carryMergeState(st.Snapshot, snap.ChangeRequestStatus)
	var matched string
	if !st.Baselined {
		st.Baselined = true
		st.SeenActivity = nil
		for _, a := range snap.Activity {
			st.SeenActivity = append(st.SeenActivity, a.ID)
		}
	} else {
		changes, seen := diffStatus(st.Snapshot, st.SeenActivity, snap)
		st.SeenActivity = seen
		for _, c := range changes {
			if st.Change == protocol.PRChangeAny || c.kind == st.Change {
				matched = c.kind
				if matched == "" {
					matched = protocol.PRChangeAny
				}
				break
			}
		}
	}
	st.Snapshot = snap.ChangeRequestStatus
	t.persistLocked(ownerID, st)
	if st.Snapshot.State != "open" {
		t.deps.Poller.Unobserve(triggerPollKey(ownerID), nil)
	}
	t.mu.Unlock()
	if matched == "" {
		return
	}
	ref, _ := protocol.ParseChangeRequestURL(st.URL)
	t.deps.Fire(ownerID, protocol.ScheduleRunTrigger{
		Source:     protocol.ScheduleTriggerPR,
		Event:      "pull_request",
		Action:     matched,
		Repository: ref.ProjectPath,
		Number:     ref.Number,
		HeadSha:    snap.HeadSha,
		URL:        st.URL,
		ReceivedAt: time.Now().UTC(),
	})
}
