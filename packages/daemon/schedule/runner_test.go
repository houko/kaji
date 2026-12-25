//go:build !js

package schedule

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type fixture struct {
	st       *store.Store
	sessions *session.Manager
	runner   *Runner
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, providers.NewRegistry(protocol.DaemonConfig{}))
}

func newFixtureWith(t *testing.T, reg *providers.Registry) *fixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(st, am, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.Close()
		_ = st.Close()
	})
	return &fixture{st: st, sessions: am, runner: r}
}

func (f *fixture) idleSession(t *testing.T) protocol.SessionSnapshot {
	t.Helper()
	ag, err := f.sessions.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "demo"},
		Prompt: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := f.sessions.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	return ag
}

func (f *fixture) waitSchedule(t *testing.T, id string, cond func(protocol.Schedule) bool) protocol.Schedule {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		sc, err := f.runner.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if cond(sc) {
			return sc
		}
		if time.Now().After(deadline) {
			t.Fatalf("schedule %s did not reach expected state: %+v", id, sc)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestHeartbeatPromptsExistingSession(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)

	sc, err := f.runner.Create(protocol.Schedule{Name: "Check in", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !sc.IsHeartbeat || sc.Cwd == "" {
		t.Fatalf("heartbeat should inherit the session context: %+v", sc)
	}
	run, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.SessionID != ag.ID {
		t.Fatalf("heartbeat started session %q, want existing %q", run.SessionID, ag.ID)
	}
	got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if got.LastStatus != protocol.ScheduleRunCompleted || got.Completed {
		t.Fatalf("unexpected schedule after manual run: %+v", got)
	}
	if n := len(f.sessions.List("", true)); n != 1 {
		t.Fatalf("heartbeat must not create sessions, have %d", n)
	}
	rows, _, _, err := f.st.FetchTimeline(ag.ID, 0, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.Item.Type == protocol.TimelineUserMessage && strings.Contains(row.Item.Text, `Schedule "Check in" fired`) && strings.Contains(row.Item.Text, "status?") {
			found = true
		}
	}
	if !found {
		t.Fatal("heartbeat prompt was not delivered to the session timeline")
	}
}

func TestHeartbeatCompletesWhenTargetArchived(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	sc, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "ping", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Archive(ag.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := f.runner.Get(sc.ID)
	if !got.Completed || got.LastStatus != protocol.ScheduleRunFailed || got.NextRunAt != nil {
		t.Fatalf("expected completed schedule after target was archived: %+v", got)
	}
	if _, err := f.runner.RunOnce(sc.ID); err != ErrScheduleCompleted {
		t.Fatalf("run-once on completed schedule: %v", err)
	}
	if _, err := f.runner.SetPaused(sc.ID, true); err != ErrScheduleCompleted {
		t.Fatalf("pause on completed schedule: %v", err)
	}
}

func TestIntervalScheduleCompletesAtMaxRunsAndArchives(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "tick", EveryMs: 1000, MaxRuns: 1, Prompt: "hello", Provider: "demo",
		Cwd: t.TempDir(), ArchiveOnFinish: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sc.NextRunAt == nil || sc.CadenceLabel() != "every 1s" {
		t.Fatalf("interval schedule not registered: %+v", sc)
	}
	got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed })
	if got.RunCount != 1 || got.NextRunAt != nil {
		t.Fatalf("expected exactly one run before completion: %+v", got)
	}
	runs, err := f.runner.Logs(sc.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%v err=%v", runs, err)
	}
	snap, ok := f.sessions.Get(runs[0].SessionID)
	if !ok || !snap.Archived {
		t.Fatalf("run session should be archived on finish: %+v", snap)
	}
	if snap.Labels["kaji.schedule-id"] != sc.ID {
		t.Fatalf("run session missing schedule label: %+v", snap.Labels)
	}
}

type fakeWorkspaces struct {
	mu       sync.Mutex
	dir      string
	created  []string
	archived []string
}

func (w *fakeWorkspaces) CreateRunWorkspace(_ context.Context, sc protocol.Schedule) (protocol.Workspace, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	id := "ws-run-" + sc.ID
	w.created = append(w.created, id)
	return protocol.Workspace{ID: id, Cwd: w.dir}, nil
}

func (w *fakeWorkspaces) ArchiveWorkspace(_ context.Context, id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.archived = append(w.archived, id)
	return nil
}

func (w *fakeWorkspaces) ProcessEnv(string, string) map[string]string {
	return map[string]string{"KAJI_RUN_WORKSPACE_ENV": "1"}
}

func (w *fakeWorkspaces) RedactOutput(_, text string) string { return text }

func TestIsolatedRunUsesAndArchivesRunWorkspace(t *testing.T) {
	f := newFixture(t)
	ws := &fakeWorkspaces{dir: t.TempDir()}
	f.runner.SetWorkspaceOps(ws)
	sc, err := f.runner.Create(protocol.Schedule{
		Cron: "0 0 1 1 *", Prompt: "hello", Provider: "demo", Cwd: ws.dir,
		Isolation: protocol.ScheduleIsolationLocal, ArchiveOnFinish: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.WorkspaceID != "ws-run-"+sc.ID {
		t.Fatalf("run workspace %q", run.WorkspaceID)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if len(ws.archived) != 1 || ws.archived[0] != run.WorkspaceID {
		t.Fatalf("run workspace not archived: %+v", ws.archived)
	}
	if snap, _ := f.sessions.Get(run.SessionID); snap.WorkspaceID != run.WorkspaceID {
		t.Fatalf("session ran in %q, want %q", snap.WorkspaceID, run.WorkspaceID)
	}
}

// The runs of a schedule are not children of a session: they take neither its provider nor its rules.
func TestScheduleWithoutProviderKeepsRunningTheDemoSession(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	if _, err := f.sessions.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Rules: []protocol.AppliedRule{{ID: "r", Scope: "global", Body: "Write English.", Version: 1}}}}); err != nil {
		t.Fatal(err)
	}
	sc, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "hello", WorkspaceID: "ws-1", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if snap, ok := f.sessions.Get(run.SessionID); !ok || snap.Provider != "demo" || len(snap.Rules) != 0 {
		t.Fatalf("scheduled session = %+v", snap)
	}
}

func TestScheduleValidation(t *testing.T) {
	f := newFixture(t)
	past := time.Now().Add(-time.Hour)
	cases := []struct {
		name string
		sc   protocol.Schedule
		want string
	}{
		{"missing cadence", protocol.Schedule{Prompt: "x"}, "cron expression or an interval"},
		{"bad timezone", protocol.Schedule{Prompt: "x", Cron: "0 9 * * *", Timezone: "Mars/Olympus"}, "invalid timezone"},
		{"bad cron", protocol.Schedule{Prompt: "x", Cron: "nope"}, "invalid cron"},
		{"sub-second interval", protocol.Schedule{Prompt: "x", EveryMs: 10}, "at least 1s"},
		{"empty prompt", protocol.Schedule{Cron: "0 9 * * *"}, "prompt is required"},
		{"expired", protocol.Schedule{Prompt: "x", Cron: "0 9 * * *", ExpiresAt: &past}, "future"},
		{"unknown session", protocol.Schedule{Prompt: "x", Cron: "0 9 * * *", TargetSessionID: "missing"}, "not found"},
		{"bad isolation", protocol.Schedule{Prompt: "x", Cron: "0 9 * * *", Isolation: "vm"}, "invalid isolation"},
	}
	for _, tc := range cases {
		if _, err := f.runner.Create(tc.sc); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want error containing %q", tc.name, err, tc.want)
		}
	}
	sc, err := f.runner.Create(protocol.Schedule{Prompt: "x", Cron: "0 9 * * *", Timezone: "Asia/Tokyo"})
	if err != nil {
		t.Fatal(err)
	}
	if sc.NextRunAt == nil {
		t.Fatal("timezone schedule not registered")
	}
	if h := sc.NextRunAt.In(mustLoc(t, "Asia/Tokyo")).Hour(); h != 9 {
		t.Fatalf("next run at %v is not 09:00 Tokyo", sc.NextRunAt)
	}
}

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestUpdateKeepsDaemonOwnedFieldsAndRestartRecovery(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "a", Prompt: "x", Cron: "0 9 * * *", MaxRuns: 5})
	if err != nil {
		t.Fatal(err)
	}
	// A run left "running" by a crashed daemon.
	stale := protocol.ScheduleRun{ID: "run-stale", ScheduleID: sc.ID, Status: protocol.ScheduleRunRunning, StartedAt: time.Now().UTC()}
	if err := f.st.SaveScheduleRun(stale); err != nil {
		t.Fatal(err)
	}
	edited := sc
	edited.Name = "b"
	edited.RunCount = 99
	edited.Completed = true
	edited.Cron = ""
	edited.EveryMs = int64(time.Hour / time.Millisecond)
	updated, err := f.runner.Update(edited)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "b" || updated.RunCount != 0 || updated.Completed || updated.CadenceLabel() != "every 1h" {
		t.Fatalf("update overwrote daemon-owned fields: %+v", updated)
	}

	r2, err := NewRunner(f.st, f.sessions, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	runs, _ := r2.Logs(sc.ID, 10)
	if len(runs) != 1 || runs[0].Status != protocol.ScheduleRunInterrupted || !strings.Contains(runs[0].Error, "daemon stopped") {
		t.Fatalf("stale run not interrupted on restart: %+v", runs)
	}
}

func TestAnchoredIntervalSurvivesRestart(t *testing.T) {
	anchor := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := anchoredEvery{anchor: anchor, every: 24 * time.Hour}
	for _, tc := range []struct{ at, want time.Time }{
		{anchor.Add(-time.Hour), anchor.Add(24 * time.Hour)},
		{anchor, anchor.Add(24 * time.Hour)},
		{anchor.Add(30 * time.Hour), anchor.Add(48 * time.Hour)},
		{anchor.Add(48 * time.Hour), anchor.Add(72 * time.Hour)},
	} {
		if got := s.Next(tc.at); !got.Equal(tc.want) {
			t.Fatalf("Next(%v) = %v, want %v", tc.at, got, tc.want)
		}
	}

	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "daily", Prompt: "x", EveryMs: int64(24 * time.Hour / time.Millisecond)})
	if err != nil {
		t.Fatal(err)
	}
	if sc.NextRunAt == nil {
		t.Fatal("interval schedule has no next run")
	}
	// A daemon restart must keep the next run on the same grid instead of restarting the interval.
	r2, err := NewRunner(f.st, f.sessions, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	again, err := r2.Get(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.NextRunAt == nil || !again.NextRunAt.Equal(*sc.NextRunAt) {
		t.Fatalf("next run moved across restart: %v -> %v", sc.NextRunAt, again.NextRunAt)
	}
}

func TestHeartbeatWithArchivedTargetCanStillBePausedAndEdited(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "hb", Cron: "0 0 1 1 *", Prompt: "ping", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.Archive(ag.ID, true); err != nil {
		t.Fatal(err)
	}
	paused, err := f.runner.SetPaused(sc.ID, true)
	if err != nil || !paused.Paused {
		t.Fatalf("pause heartbeat with archived target: %+v, %v", paused, err)
	}
	paused.Name = "renamed"
	if renamed, err := f.runner.Update(paused); err != nil || renamed.Name != "renamed" {
		t.Fatalf("rename heartbeat with archived target: %+v, %v", renamed, err)
	}
	// Retargeting to an archived session is still rejected.
	other := f.idleSession(t)
	if _, err := f.sessions.Archive(other.ID, true); err != nil {
		t.Fatal(err)
	}
	paused.TargetSessionID = other.ID
	if _, err := f.runner.Update(paused); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("expected archived retarget to fail, got %v", err)
	}
}

func TestScheduleNeedsAnExistingDirectory(t *testing.T) {
	f := newFixture(t)
	gone := filepath.Join(t.TempDir(), "work")
	base := protocol.Schedule{Name: "hourly", EveryMs: time.Hour.Milliseconds(), Prompt: "hello", Provider: "demo", Cwd: gone}
	if _, err := f.runner.Create(base); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("a schedule for a missing directory: %v", err)
	}
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	sc, err := f.runner.Create(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	sc.Name = "renamed"
	if sc, err = f.runner.Update(sc); err != nil {
		t.Fatalf("a schedule whose directory is gone must stay editable: %v", err)
	}
	if run, err := f.runner.RunOnce(sc.ID); err != nil || run.Status != protocol.ScheduleRunFailed || !strings.Contains(run.Error, "no longer exists") {
		t.Fatalf("a run in a missing directory = %+v, %v", run, err)
	}
	sc = f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed })

	sc.Prompt = "hello again"
	if sc, err = f.runner.Update(sc); err != nil || !sc.Completed {
		t.Fatalf("an unrelated change revived the schedule: %+v, %v", sc, err)
	}
	sc.Cwd = filepath.Join(gone, "typo")
	if _, err := f.runner.Update(sc); err == nil {
		t.Fatal("a missing directory was accepted by an update")
	}
	sc.Cwd = t.TempDir()
	if sc, err = f.runner.Update(sc); err != nil || sc.Completed || sc.NextRunAt == nil {
		t.Fatalf("the corrected directory did not revive the schedule: %+v, %v", sc, err)
	}
}

func TestScheduleStartsAgainOnceItsDirectoryIsBack(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(t.TempDir(), "work")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sc, err := f.runner.Create(protocol.Schedule{EveryMs: time.Hour.Milliseconds(), Prompt: "hello", Provider: "demo", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatal(err)
	}
	sc = f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed })
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if sc, err = f.runner.Update(sc); err != nil || sc.Completed || sc.NextRunAt == nil {
		t.Fatalf("the directory that is back did not revive the schedule: %+v, %v", sc, err)
	}
	if run, err := f.runner.RunOnce(sc.ID); err != nil || run.Status == protocol.ScheduleRunFailed {
		t.Fatalf("a run in the directory = %+v, %v", run, err)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 2 })

	// A schedule that ended for another reason stays ended, although its directory exists.
	sc, _ = f.runner.Get(sc.ID)
	sc.Completed = true
	if _, err := f.st.SaveSchedule(sc); err != nil {
		t.Fatal(err)
	}
	sc.Name = "renamed"
	if sc, err = f.runner.Update(sc); err != nil || !sc.Completed {
		t.Fatalf("an unrelated change revived the schedule: %+v, %v", sc, err)
	}
}

// A run someone stopped did not do its work, and its session holds what it did until then.
func TestStoppedRunFailsAndKeepsItsSession(t *testing.T) {
	for _, silent := range []bool{false, true} {
		f := newFixture(t)
		ws := &fakeWorkspaces{dir: t.TempDir()}
		f.runner.SetWorkspaceOps(ws)
		sc, err := f.runner.Create(protocol.Schedule{
			Cron: "0 0 1 1 *", Prompt: "hang forever", Provider: "demo", Cwd: ws.dir, Silent: silent,
			Isolation: protocol.ScheduleIsolationLocal, ArchiveOnFinish: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		run, err := f.runner.RunOnce(sc.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.abortAndWait(t, run.SessionID)
		f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
		if got := f.runs(t, sc.ID)[0]; got.Status != protocol.ScheduleRunFailed || !strings.Contains(got.Error, "stopped") {
			t.Fatalf("silent %v: run = %+v", silent, got)
		}
		if snap, _ := f.sessions.Get(run.SessionID); snap.Archived {
			t.Fatalf("silent %v: the stopped session was archived", silent)
		}
		ws.mu.Lock()
		archived := len(ws.archived)
		ws.mu.Unlock()
		if archived != 0 {
			t.Fatalf("silent %v: the stopped run's workspace was archived", silent)
		}
	}
}
