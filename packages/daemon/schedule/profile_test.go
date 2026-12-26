//go:build !js

package schedule

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestScheduleStartsFromAProfile(t *testing.T) {
	f := newFixture(t)
	pm := profiles.NewManager(f.st)
	p, err := pm.SaveProfile(protocol.SessionProfile{Name: "Nightly", Provider: "demo", Model: "kaji-fast", Mode: "plan", SystemPrompt: "Report only."})
	if err != nil {
		t.Fatal(err)
	}
	sc, err := f.runner.Create(protocol.Schedule{Name: "nightly", Cron: "0 0 1 1 *", Prompt: "look", Cwd: t.TempDir(), ProfileID: " nightly "})
	if err != nil {
		t.Fatal(err)
	}
	if sc.ProfileID != p.ID || sc.Provider != "" {
		t.Fatalf("schedule = %+v", sc)
	}
	run := f.runAndSettle(t, sc.ID)
	snap, ok := f.sessions.Get(run.SessionID)
	if !ok || run.Status != protocol.ScheduleRunCompleted || snap.ProfileID != p.ID || snap.Provider != "demo" || snap.Model != "kaji-fast" || snap.Mode != "plan" {
		t.Fatalf("run = %+v, session = %+v", run, snap)
	}

	// An edit by an app that does not know profiles keeps it.
	older := sc
	older.ProfileID = ""
	if sc, err = f.runner.Update(older); err != nil || sc.ProfileID != p.ID {
		t.Fatalf("after the edit of an older app: %+v, %v", sc, err)
	}

	// A profile deleted later fails the runs with its reason, and the schedule can still be edited.
	if err := f.st.DeleteProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	sc.Name = "renamed"
	if sc, err = f.runner.Update(sc); err != nil || sc.Name != "renamed" {
		t.Fatalf("update = %+v, %v", sc, err)
	}
	if run := f.runAndSettle(t, sc.ID); run.Status != protocol.ScheduleRunFailed || !strings.Contains(run.Error, "profile") {
		t.Fatalf("run without its profile = %+v", run)
	}
	if _, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "x", Cwd: t.TempDir(), ProfileID: "nope"}); err == nil {
		t.Fatal("a schedule takes a profile that does not exist")
	}
	ag := f.idleSession(t)
	beat, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "x", TargetSessionID: ag.ID, ProfileID: "nope"})
	if err != nil || beat.ProfileID != "" {
		t.Fatalf("a session that exists has its own setup: %+v, %v", beat, err)
	}
}
