//go:build !js

package schedule

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func in(d time.Duration) *time.Time {
	t := time.Now().Add(d)
	return &t
}

func TestOneTimeScheduleRunsOnceAndIsArmedAgain(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "tonight", At: in(3 * time.Second), Prompt: "hello", Provider: "demo", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if sc.NextRunAt == nil || !sc.NextRunAt.Equal(*sc.At) {
		t.Fatalf("next run = %v, want %v", sc.NextRunAt, sc.At)
	}
	// A run by hand before its time does not use it up.
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatal(err)
	}
	done := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed })
	runs := f.runs(t, sc.ID)
	if done.NextRunAt != nil || len(runs) != 2 || runs[0].Manual == runs[1].Manual {
		t.Fatalf("next run %v after %+v", done.NextRunAt, runs)
	}
	f.runner.reconcile(time.Now().Add(time.Hour), true)
	if n := len(f.runs(t, sc.ID)); n != 2 {
		t.Fatalf("%d runs after the one there was to be", n)
	}

	done.Name = "renamed"
	if done, err = f.runner.Update(done); err != nil || !done.Completed {
		t.Fatalf("renaming: completed %v, %v", done.Completed, err)
	}
	done.At = in(time.Hour)
	if done, err = f.runner.Update(done); err != nil || done.Completed || done.NextRunAt == nil {
		t.Fatalf("another time: %+v, %v", done, err)
	}
}

func TestOneTimeRunMissedWhileOffStartsOnce(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{At: in(time.Hour), Prompt: "hello", Provider: "demo", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).UTC()
	sc.At = &past
	if _, err := f.st.SaveSchedule(sc); err != nil {
		t.Fatal(err)
	}
	next, err := NewRunner(f.st, f.sessions, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.reconcile(time.Now(), false)
	next.reconcile(time.Now(), false)
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed })
	if n := len(f.runs(t, sc.ID)); n != 1 {
		t.Fatalf("%d runs", n)
	}
}

// A run that the daemon's end cut short may have done its work, so it is not repeated.
func TestInterruptedOneTimeRunIsNotRepeated(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{At: in(time.Hour), Prompt: "hello", Provider: "demo", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).UTC()
	sc.At = &past
	if _, err := f.st.SaveSchedule(sc); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SaveScheduleRun(protocol.ScheduleRun{ID: "run-1", ScheduleID: sc.ID, Status: protocol.ScheduleRunRunning, StartedAt: past}); err != nil {
		t.Fatal(err)
	}
	next, err := NewRunner(f.st, f.sessions, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.reconcile(time.Now(), false)
	if got, _ := next.Get(sc.ID); !got.Completed || len(f.runs(t, sc.ID)) != 1 {
		t.Fatalf("completed %v after %+v", got.Completed, f.runs(t, sc.ID))
	}
}

func TestOneTimeScheduleValidation(t *testing.T) {
	f := newFixture(t)
	base := protocol.Schedule{Prompt: "hello", Provider: "demo", Cwd: t.TempDir()}
	for name, edit := range map[string]func(*protocol.Schedule){
		"a time that passed": func(sc *protocol.Schedule) { sc.At = in(-time.Minute) },
		"a time and a cron":  func(sc *protocol.Schedule) { sc.At, sc.Cron = in(time.Hour), "0 9 * * *" },
		"a time and a trigger": func(sc *protocol.Schedule) {
			sc.At, sc.Webhook = in(time.Hour), &protocol.ScheduleWebhookTrigger{Preset: protocol.WebhookPresetGitHub}
		},
		"a limit below zero":  func(sc *protocol.Schedule) { sc.At, sc.TimeLimitMinutes = in(time.Hour), -1 },
		"no time and no cron": func(*protocol.Schedule) {},
		"a limit above a week": func(sc *protocol.Schedule) {
			sc.Cron, sc.TimeLimitMinutes = "0 9 * * *", protocol.MaxScheduleTimeLimitMinutes+1
		},
	} {
		sc := base
		edit(&sc)
		if _, err := f.runner.Create(sc); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	sc := base
	sc.At, sc.Paused = in(time.Hour), true
	saved, err := f.runner.Create(sc)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute).UTC()
	saved.At = &past
	if _, err := f.st.SaveSchedule(saved); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.SetPaused(saved.ID, false); err == nil {
		t.Error("a schedule whose time passed while it was paused was resumed")
	}
}

func TestRunStopsAtItsTimeLimit(t *testing.T) {
	f := newFixture(t)
	var later atomic.Int64
	f.runner.now = func() time.Time { return time.Now().UTC().Add(time.Duration(later.Load())) }
	sc, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "hang forever", Provider: "demo", Cwd: t.TempDir(), TimeLimitMinutes: 30, ArchiveOnFinish: true, PreRun: &protocol.ScheduleHook{Command: "sleep 1"}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	// By the time the session starts the run is almost at its limit.
	later.Store(int64(30*time.Minute - 2*time.Second))
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	got := f.runs(t, sc.ID)[0]
	if got.ID != run.ID || got.Status != protocol.ScheduleRunFailed || !strings.Contains(got.Error, "time limit of 30m") {
		t.Fatalf("run = %+v", got)
	}
	if snap, _ := f.sessions.Get(got.SessionID); snap.Archived || snap.Status == protocol.SessionStatusRunning {
		t.Fatalf("session: archived %v, %s", snap.Archived, snap.Status)
	}
}
