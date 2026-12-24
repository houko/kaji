//go:build !js

package locks

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type rig struct {
	mu     sync.Mutex
	saved  map[string][]byte
	agents map[string]protocol.AgentSnapshot
	sent   []string
	refuse map[string]bool
}

func newRig(ids ...string) *rig {
	r := &rig{saved: map[string][]byte{}, agents: map[string]protocol.AgentSnapshot{}, refuse: map[string]bool{}}
	for _, id := range ids {
		r.agents[id] = protocol.AgentSnapshot{ID: id, Title: "Agent " + id, Cwd: "/src/app/" + id, Status: protocol.AgentStatusIdle}
	}
	return r
}

func (r *rig) set(id string, edit func(*protocol.AgentSnapshot)) protocol.AgentSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	snap := r.agents[id]
	edit(&snap)
	r.agents[id] = snap
	return snap
}

func (r *rig) table(t *testing.T) *Table {
	t.Helper()
	tb := New(Deps{
		Load: func() (map[string][]byte, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return maps.Clone(r.saved), nil
		},
		Save: func(key string, data []byte) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.saved[key] = data
			return nil
		},
		Delete: func(key string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			delete(r.saved, key)
			return nil
		},
		Agent: func(id string) (protocol.AgentSnapshot, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			snap, ok := r.agents[id]
			return snap, ok
		},
		Deliver: func(id, event, name, _ string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.refuse[id] {
				return errors.New("agent is closed")
			}
			r.sent = append(r.sent, id+" "+event+" "+name)
			return nil
		},
		// Every folder of a path like /src/app/<worktree> belongs to the repository /src/app.
		RepoRoot: func(_ context.Context, cwd string) (string, bool) {
			return filepath.Dir(cwd), strings.HasPrefix(cwd, "/src/")
		},
		SweepInterval: time.Hour,
	})
	if err := tb.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tb.Close)
	return tb
}

func (r *rig) waitSent(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		got = slices.Clone(r.sent)
		r.mu.Unlock()
		if slices.Equal(got, want) {
			return
		}
	}
	t.Fatalf("messages %q, want %q", got, want)
}

func acquire(t *testing.T, tb *Table, req protocol.AgentLockRequest) protocol.AgentLockAcquireResult {
	t.Helper()
	res, err := tb.Acquire(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func holderOf(tb *Table, name string) string {
	for _, l := range tb.List() {
		if l.Name == name {
			return l.Holder.AgentID
		}
	}
	return ""
}

func TestWorktreesShareTheirRepositoryLock(t *testing.T) {
	r := newRig("a", "b", "c")
	tb := r.table(t)
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "a", Reason: "merge"}); !res.Acquired || res.Lock.Name != "app" || res.Lock.Repo != "/src/app" {
		t.Fatalf("first agent: %+v", res)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "a"}); !res.Acquired || res.Lock.Holder.Reason != "merge" {
		t.Fatalf("acquiring again keeps the lock and its reason: %+v", res)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "b"}); res.Acquired || res.Position != 1 || res.Lock.Holder.Title != "Agent a" {
		t.Fatalf("second agent: %+v", res)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "c"}); res.Position != 2 {
		t.Fatalf("third agent: %+v", res)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "b"}); res.Position != 1 || len(res.Lock.Queue) != 2 {
		t.Fatalf("asking again must not queue twice: %+v", res)
	}
	res, err := tb.Release(t.Context(), protocol.AgentLockRequest{AgentID: "a"})
	if err != nil || !res.Released || res.Next == nil || res.Next.AgentID != "b" || res.Next.Title != "Agent b" {
		t.Fatalf("release: %+v %v", res, err)
	}
	r.waitSent(t, "b lock-granted app")
	// A waiting agent that gives up leaves the holder alone.
	if res, err := tb.Release(t.Context(), protocol.AgentLockRequest{AgentID: "c"}); err != nil || !res.Released || res.Next.AgentID != "b" {
		t.Fatalf("leave the queue: %+v %v", res, err)
	}
	if res, _ := tb.Release(t.Context(), protocol.AgentLockRequest{AgentID: "c"}); res.Released {
		t.Fatalf("nothing left to release: %+v", res)
	}
	if _, err := tb.Release(t.Context(), protocol.AgentLockRequest{AgentID: "b"}); err != nil {
		t.Fatal(err)
	}
	if list := tb.List(); len(list) != 0 || len(r.saved) != 0 {
		t.Fatalf("released lock is still there: %+v %v", list, r.saved)
	}
}

func TestResourceLocks(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "a", Resource: "Android-Emulator"}); !res.Acquired || res.Lock.Repo != "" {
		t.Fatalf("resource: %+v", res)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "b", Resource: " android-emulator ", NoWait: true}); res.Acquired || res.Position != 0 || len(res.Lock.Queue) != 0 {
		t.Fatalf("names ignore case, and noWait stays out of the queue: %+v", res)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "b"}); !res.Acquired {
		t.Fatalf("a resource does not block the repository: %+v", res)
	}
	if _, err := tb.Acquire(t.Context(), protocol.AgentLockRequest{AgentID: "a", Cwd: "/tmp/x"}); err == nil {
		t.Fatal("a folder outside a repository has no lock")
	}
	if _, err := tb.Acquire(t.Context(), protocol.AgentLockRequest{AgentID: "nobody", Resource: "x"}); err == nil {
		t.Fatal("an unknown agent cannot hold a lock")
	}
}

func TestAgentsCannotWaitForEachOther(t *testing.T) {
	r := newRig("a", "b", "c")
	tb := r.table(t)
	acquire(t, tb, protocol.AgentLockRequest{AgentID: "a", Resource: "x"})
	acquire(t, tb, protocol.AgentLockRequest{AgentID: "b", Resource: "y"})
	if _, err := tb.Acquire(t.Context(), protocol.AgentLockRequest{AgentID: "a", Resource: "y"}); err == nil || !strings.Contains(err.Error(), "release that first") {
		t.Fatalf("waiting with a lock in hand: %v", err)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "a", Resource: "y", NoWait: true}); res.Acquired {
		t.Fatalf("noWait may still ask: %+v", res)
	}
	if res := acquire(t, tb, protocol.AgentLockRequest{AgentID: "a", Resource: "z"}); !res.Acquired {
		t.Fatalf("a free lock can be added: %+v", res)
	}
	acquire(t, tb, protocol.AgentLockRequest{AgentID: "c", Resource: "x"})
	if _, err := tb.Acquire(t.Context(), protocol.AgentLockRequest{AgentID: "c", Resource: "free"}); err == nil {
		t.Fatal("a waiting agent must not take other locks, as it would then wait while holding one")
	}
}

func TestLocksOfGoneAgentsMoveOn(t *testing.T) {
	r := newRig("a", "b", "c", "d")
	tb := r.table(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		acquire(t, tb, protocol.AgentLockRequest{AgentID: id})
	}
	tb.Drop("b")
	r.mu.Lock()
	r.refuse["c"] = true
	r.mu.Unlock()
	tb.AgentUpdated(r.set("a", func(s *protocol.AgentSnapshot) { s.Archived = true }))
	// b left the queue and c cannot be woken, so d is next.
	r.waitSent(t, "d lock-granted app")
	if got := holderOf(tb, "app"); got != "d" {
		t.Fatalf("holder %q", got)
	}
}

func TestIdleHolderLosesTheLockOnlyWhileOthersWait(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	start := time.Now()
	acquire(t, tb, protocol.AgentLockRequest{AgentID: "a"})
	tb.sweep(start)
	tb.sweep(start.Add(time.Hour))
	if got := holderOf(tb, "app"); got != "a" {
		t.Fatalf("nobody waits, holder %q", got)
	}
	acquire(t, tb, protocol.AgentLockRequest{AgentID: "b"})
	tb.sweep(start)
	tb.sweep(start.Add(DefaultIdleLimit - time.Second))
	// A turn between two checks restarts the clock.
	tb.AgentUpdated(r.set("a", func(s *protocol.AgentSnapshot) { s.Status = protocol.AgentStatusRunning }))
	tb.AgentUpdated(r.set("a", func(s *protocol.AgentSnapshot) { s.Status = protocol.AgentStatusIdle }))
	second := start.Add(DefaultIdleLimit)
	tb.sweep(second)
	tb.sweep(second.Add(DefaultIdleLimit - time.Second))
	if got := holderOf(tb, "app"); got != "a" {
		t.Fatalf("within the limit, holder %q", got)
	}
	tb.sweep(second.Add(DefaultIdleLimit))
	r.waitSent(t, "a lock-lost app", "b lock-granted app")
	if got := holderOf(tb, "app"); got != "b" {
		t.Fatalf("holder %q", got)
	}
}

func TestUserReleaseTellsTheHolder(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	acquire(t, tb, protocol.AgentLockRequest{AgentID: "a"})
	acquire(t, tb, protocol.AgentLockRequest{AgentID: "b"})
	res, err := tb.Release(t.Context(), protocol.AgentLockRequest{Cwd: "/src/app/a"})
	if err != nil || !res.Released || res.Next.AgentID != "b" {
		t.Fatalf("release: %+v %v", res, err)
	}
	r.waitSent(t, "a lock-lost app", "b lock-granted app")
}

func TestLocksSurviveARestart(t *testing.T) {
	r := newRig("a", "b", "c")
	tb := r.table(t)
	for _, id := range []string{"a", "b", "c"} {
		acquire(t, tb, protocol.AgentLockRequest{AgentID: id})
	}
	tb.Close()
	if _, err := tb.Acquire(t.Context(), protocol.AgentLockRequest{AgentID: "a", Resource: "x"}); err == nil {
		t.Fatal("a closed table takes no locks")
	}

	// The holder went away while the daemon was down.
	r.set("a", func(s *protocol.AgentSnapshot) { s.Archived = true })
	tb = r.table(t)
	r.waitSent(t, "b lock-granted app")
	if name, waits := tb.Waiting("c"); !waits || name != "app" {
		t.Fatalf("queue lost: %q %v", name, waits)
	}
	tb.Close()

	// The daemon stopped after handing the lock over and before saying so.
	r.mu.Lock()
	for key, data := range r.saved {
		r.saved[key] = []byte(strings.Replace(string(data), `"agentId":"b"`, `"agentId":"b","untold":true`, 1))
	}
	r.mu.Unlock()
	tb = r.table(t)
	r.waitSent(t, "b lock-granted app", "b lock-granted app")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, waits := tb.Waiting("b"); !waits {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a told holder still counts as waiting")
		}
	}
}
