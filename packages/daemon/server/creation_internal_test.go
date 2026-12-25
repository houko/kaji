//go:build !js

package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeCreation struct {
	mu            sync.Mutex
	workspaces    map[string]bool
	sessions      map[string]bool
	provisions    atomic.Int32
	sessionStarts atomic.Int32
	prompts       atomic.Int32
	provisionFn   func(id string) error
	sessionFn     func(id string) error
	promptFn      func() error
	gate          chan struct{}
}

func newFakeCreation() *fakeCreation {
	return &fakeCreation{workspaces: map[string]bool{}, sessions: map[string]bool{}}
}

func (f *fakeCreation) input(key string, request any) creationInput {
	return creationInput{
		kind:       protocol.CreationKindWorkspace,
		key:        key,
		request:    request,
		hasSession: true,
		hasPrompt:  true,
		workspaceExists: func(id string) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.workspaces[id]
		},
		sessionExists: func(id string) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.sessions[id]
		},
		provision: func(_ context.Context, id string) (protocol.Workspace, error) {
			f.provisions.Add(1)
			if f.gate != nil {
				<-f.gate
			}
			if f.provisionFn != nil {
				if err := f.provisionFn(id); err != nil {
					return protocol.Workspace{}, err
				}
			}
			f.mu.Lock()
			f.workspaces[id] = true
			f.mu.Unlock()
			return protocol.Workspace{ID: id, Cwd: "/demo"}, nil
		},
		createSession: func(id string, ws *protocol.Workspace) (protocol.SessionSnapshot, error) {
			f.sessionStarts.Add(1)
			if f.sessionFn != nil {
				if err := f.sessionFn(id); err != nil {
					return protocol.SessionSnapshot{}, err
				}
			}
			f.mu.Lock()
			f.sessions[id] = true
			f.mu.Unlock()
			return protocol.SessionSnapshot{ID: id, WorkspaceID: ws.ID}, nil
		},
		sendPrompt: func(ag protocol.SessionSnapshot, _ string) (protocol.SessionSnapshot, error) {
			f.prompts.Add(1)
			if f.promptFn != nil {
				if err := f.promptFn(); err != nil {
					return protocol.SessionSnapshot{}, err
				}
			}
			ag.Status = protocol.SessionStatusRunning
			return ag, nil
		},
	}
}

func newTestCreationService(t *testing.T) (*creationService, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return newCreationService(st), st
}

func TestCreationServicePhasesAndReplay(t *testing.T) {
	svc, _ := newTestCreationService(t)
	f := newFakeCreation()
	var phases []protocol.CreationPhase
	var revisions []int
	snap, err := svc.create(context.Background(), f.input("k1", map[string]string{"cwd": "/demo"}), func(s protocol.CreationSnapshot) {
		phases = append(phases, s.Phase)
		revisions = append(revisions, s.Revision)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.CreationPhase{protocol.CreationAccepted, protocol.CreationWorkspaceReady, protocol.CreationSessionReady, protocol.CreationPromptStarted, protocol.CreationCompleted}
	if len(phases) != len(want) {
		t.Fatalf("phases = %v, want %v", phases, want)
	}
	for i := range want {
		if phases[i] != want[i] {
			t.Fatalf("phases = %v, want %v", phases, want)
		}
		if i > 0 && revisions[i] <= revisions[i-1] {
			t.Fatalf("revisions must increase: %v", revisions)
		}
	}
	if snap.Workspace == nil || snap.Session == nil || snap.Session.WorkspaceID != snap.WorkspaceID {
		t.Fatalf("incomplete snapshot: %+v", snap)
	}

	again, err := svc.create(context.Background(), f.input("k1", map[string]string{"cwd": "/demo"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.WorkspaceID != snap.WorkspaceID || again.SessionID != snap.SessionID || again.Revision != snap.Revision {
		t.Fatalf("replay differs: %+v vs %+v", again, snap)
	}
	if f.provisions.Load() != 1 || f.sessionStarts.Load() != 1 || f.prompts.Load() != 1 {
		t.Fatalf("side effects ran more than once: provision=%d session=%d prompt=%d", f.provisions.Load(), f.sessionStarts.Load(), f.prompts.Load())
	}

	if _, err := svc.create(context.Background(), f.input("k1", map[string]string{"cwd": "/other"}), nil); err == nil || err.Error() != "workspace_request_key_conflict" {
		t.Fatalf("expected key conflict, got %v", err)
	}
}

func TestCreationServiceConcurrentDuplicateWaitsForRun(t *testing.T) {
	svc, _ := newTestCreationService(t)
	f := newFakeCreation()
	f.gate = make(chan struct{})
	results := make(chan protocol.CreationSnapshot, 2)
	for range 2 {
		go func() {
			snap, err := svc.create(context.Background(), f.input("k2", "same"), nil)
			if err != nil {
				t.Error(err)
			}
			results <- snap
		}()
	}
	// Both requests are admitted before provisioning is released; only one may run.
	deadline := time.Now().Add(5 * time.Second)
	for f.provisions.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("provision never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	close(f.gate)
	a, b := <-results, <-results
	if a.WorkspaceID != b.WorkspaceID || a.Phase != protocol.CreationCompleted || b.Phase != protocol.CreationCompleted {
		t.Fatalf("duplicate did not share the run: %+v / %+v", a, b)
	}
	if f.provisions.Load() != 1 {
		t.Fatalf("provision ran %d times", f.provisions.Load())
	}
}

func TestCreationServiceRejectedStageRetriesUnderSameIDs(t *testing.T) {
	svc, _ := newTestCreationService(t)
	f := newFakeCreation()
	fail := true
	f.sessionFn = func(string) error {
		if fail {
			return errors.New("unknown provider \"nope\"")
		}
		return nil
	}
	first, err := svc.create(context.Background(), f.input("k3", "req"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.Phase != protocol.CreationFailed || first.FailedStage != protocol.CreationStageSession || first.OutcomeUnknown {
		t.Fatalf("expected a retryable session failure, got %+v", first)
	}
	fail = false
	second, err := svc.create(context.Background(), f.input("k3", "req"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Phase != protocol.CreationCompleted || second.WorkspaceID != first.WorkspaceID || second.SessionID != first.SessionID {
		t.Fatalf("retry should resume under the claimed IDs: %+v", second)
	}
	if f.provisions.Load() != 1 {
		t.Fatalf("workspace must not be provisioned again, got %d", f.provisions.Load())
	}
}

func TestCreationServicePartialWorkspaceIsOutcomeUnknown(t *testing.T) {
	svc, _ := newTestCreationService(t)
	f := newFakeCreation()
	f.provisionFn = func(string) error { return errors.New("git worktree add failed") }
	first, err := svc.create(context.Background(), f.input("k4", "req"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !first.OutcomeUnknown || first.FailedStage != protocol.CreationStageWorkspace {
		t.Fatalf("a non-rejected provisioning failure must be unknown, got %+v", first)
	}
	f.provisionFn = nil
	again, _ := svc.create(context.Background(), f.input("k4", "req"), nil)
	if !again.OutcomeUnknown || f.provisions.Load() != 1 {
		t.Fatalf("unknown outcome must not be retried: %+v (provisions=%d)", again, f.provisions.Load())
	}

	f2 := newFakeCreation()
	f2.provisionFn = func(string) error { return creationRejectedError{errors.New("workspace requires cwd or projectId")} }
	rejected, _ := svc.create(context.Background(), f2.input("k5", "req"), nil)
	if rejected.OutcomeUnknown || rejected.Phase != protocol.CreationFailed {
		t.Fatalf("a rejected request should be retryable: %+v", rejected)
	}
}

func TestCreationServicePromptOutcomeUnknown(t *testing.T) {
	svc, _ := newTestCreationService(t)
	f := newFakeCreation()
	f.promptFn = func() error { return session.ErrRequestOutcomeUnknown }
	snap, _ := svc.create(context.Background(), f.input("k6", "req"), nil)
	if !snap.OutcomeUnknown || snap.FailedStage != protocol.CreationStagePrompt {
		t.Fatalf("expected unknown prompt outcome, got %+v", snap)
	}
}

func TestCreationServiceRecoversInterruptedReceipts(t *testing.T) {
	svc, st := newTestCreationService(t)
	f := newFakeCreation()

	// Interrupted while provisioning: a worktree may exist, so the outcome is unknown.
	wsIdentity := creationIdentity(protocol.CreationKindWorkspace, "crash-ws")
	in := f.input("crash-ws", "req")
	rec := store.CreationReceipt{Fingerprint: digestJSON(in.request), InFlight: protocol.CreationStageWorkspace, Snapshot: initialCreationSnapshot(in)}
	if err := st.SaveCreationReceipt(wsIdentity, rec); err != nil {
		t.Fatal(err)
	}
	snap, unsubscribe, err := svc.subscribe(protocol.CreationKindWorkspace, "crash-ws", func(protocol.CreationSnapshot) {}, in.workspaceExists, in.sessionExists)
	if err != nil {
		t.Fatal(err)
	}
	unsubscribe()
	if snap == nil || !snap.OutcomeUnknown || snap.Error != "workspace_request_outcome_unknown" {
		t.Fatalf("expected unknown outcome after interrupted provisioning, got %+v", snap)
	}

	// Interrupted before the session was registered: resume under the same IDs.
	agIdentity := creationIdentity(protocol.CreationKindWorkspace, "crash-session")
	in2 := f.input("crash-session", "req")
	rec2 := store.CreationReceipt{Fingerprint: digestJSON(in2.request), InFlight: protocol.CreationStageSession, Snapshot: initialCreationSnapshot(in2)}
	ws := protocol.Workspace{ID: rec2.Snapshot.WorkspaceID}
	rec2.Snapshot.Workspace = &ws
	rec2.Snapshot.Phase = protocol.CreationWorkspaceReady
	if err := st.SaveCreationReceipt(agIdentity, rec2); err != nil {
		t.Fatal(err)
	}
	resumed, err := svc.create(context.Background(), in2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Phase != protocol.CreationCompleted || resumed.SessionID != rec2.Snapshot.SessionID || f.provisions.Load() != 0 {
		t.Fatalf("expected resumed creation under the claimed session ID, got %+v (provisions=%d)", resumed, f.provisions.Load())
	}
}

func TestCreationServiceRejectsTakenSessionID(t *testing.T) {
	svc, st := newTestCreationService(t)
	f := newFakeCreation()
	f.sessions["se-taken"] = true
	in := f.input("k-taken", "req")
	in.kind = protocol.CreationKindSession
	in.provision = nil
	in.sessionID = "se-taken"
	if _, err := svc.create(context.Background(), in, nil); !errors.Is(err, session.ErrSessionIDConflict) {
		t.Fatalf("expected session_id_conflict, got %v", err)
	}
	if _, ok, err := st.GetCreationReceipt(creationIdentity(protocol.CreationKindSession, "k-taken")); err != nil || ok {
		t.Fatalf("a rejected admission must leave no receipt (ok=%v err=%v)", ok, err)
	}

	// The ID is taken by someone else between admission and the session stage: a retryable failure, not an unknown outcome.
	in2 := f.input("k-race", "req")
	in2.kind = protocol.CreationKindSession
	in2.provision = nil
	in2.sessionID = "se-raced"
	f.sessionFn = func(id string) error {
		f.mu.Lock()
		f.sessions[id] = true
		f.mu.Unlock()
		return session.ErrSessionIDConflict
	}
	snap, err := svc.create(context.Background(), in2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Phase != protocol.CreationFailed || snap.OutcomeUnknown || snap.FailedStage != protocol.CreationStageSession {
		t.Fatalf("expected a known conflict failure, got %+v", snap)
	}
}

func TestCreationServiceSettlesStrandedReceipt(t *testing.T) {
	svc, st := newTestCreationService(t)
	f := newFakeCreation()
	in := f.input("stranded", "req")
	rec := store.CreationReceipt{Fingerprint: digestJSON(in.request), Snapshot: initialCreationSnapshot(in)}
	ws := protocol.Workspace{ID: rec.Snapshot.WorkspaceID}
	rec.Snapshot.Workspace = &ws
	rec.Snapshot.Phase = protocol.CreationWorkspaceReady
	f.workspaces[ws.ID] = true
	if err := st.SaveCreationReceipt(creationIdentity(protocol.CreationKindWorkspace, "stranded"), rec); err != nil {
		t.Fatal(err)
	}
	snap, unsubscribe, err := svc.subscribe(protocol.CreationKindWorkspace, "stranded", func(protocol.CreationSnapshot) {}, in.workspaceExists, in.sessionExists)
	if err != nil {
		t.Fatal(err)
	}
	unsubscribe()
	if snap == nil || snap.Phase != protocol.CreationFailed || snap.OutcomeUnknown || snap.Error != "workspace_request_interrupted" {
		t.Fatalf("a receipt stranded between stages must settle as a retryable failure, got %+v", snap)
	}
	resumed, err := svc.create(context.Background(), in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Phase != protocol.CreationCompleted || resumed.WorkspaceID != ws.ID || f.provisions.Load() != 0 {
		t.Fatalf("retry should resume after the ready workspace, got %+v (provisions=%d)", resumed, f.provisions.Load())
	}
}
