//go:build !js

package schedule

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestConditionMet(t *testing.T) {
	const until = "the deploy is live"
	for reply, want := range map[string]bool{
		"Looked at the page.\n\nCONDITION MET: the page answers with 200.": true,
		"Done.\n**CONDITION MET: version 2 is served.**\n":                 true,
		"`CONDITION MET: ok`":                             true,
		"CONDITION MET: ok\nBut I will look again later.": false,
		"CONDITION MET:":                                  false,
		"I would write `CONDITION MET: <the evidence in one short sentence>`": false,
		"CONDITION MET: <the evidence in one short sentence>":                 false,
		"The condition is not met: the page still answers with 502.":          false,
		"": false,
	} {
		if got := conditionMet(until, reply); got != want {
			t.Errorf("conditionMet(%q) = %v, want %v", reply, got, want)
		}
	}
	if conditionMet("", "CONDITION MET: ok") {
		t.Error("a schedule without a condition never meets it")
	}
}

func TestLoopStartsAtOnceAndEndsOnItsCondition(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	// A message of a moment ago does not hold the first run back.
	f.runner.NoteUserInput(ag.ID)
	sc, err := f.runner.StartLoop(protocol.LoopStartRequest{SessionID: ag.ID, Prompt: "Check the deploy\nand say what you see", EveryMs: 1000, Until: " the deploy is live "})
	if err != nil {
		t.Fatal(err)
	}
	if sc.Name != "Check the deploy" || sc.Until != "the deploy is live" || sc.MaxRuns != protocol.DefaultLoopRuns || sc.Deferred != nil || !sc.Loops(ag.ID) {
		t.Fatalf("loop = %+v", sc)
	}
	if runs, err := f.runner.Logs(sc.ID, 5); err != nil || len(runs) != 1 || runs[0].Manual {
		t.Fatalf("the first run starts at once and counts: %+v, %v", runs, err)
	}
	got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed })
	if got.RunCount != 2 || got.NextRunAt != nil || got.Loops(ag.ID) {
		t.Fatalf("the demo agent finds the condition on its second run: %+v", got)
	}
	runs, err := f.runner.Logs(sc.ID, 5)
	if err != nil || len(runs) != 2 || !runs[0].Met || runs[1].Met {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	rows, _, _, err := f.st.FetchTimeline(ag.ID, 0, 200, false)
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	for _, row := range rows {
		if row.Item.Type == protocol.TimelineUserMessage && strings.Contains(row.Item.Text, "until this condition holds:\nthe deploy is live") {
			asked++
		}
	}
	if asked != 2 {
		t.Fatalf("%d prompts name the condition, want 2", asked)
	}
}

func TestLoopEndsAfterItsRuns(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	sc, err := f.runner.StartLoop(protocol.LoopStartRequest{SessionID: ag.ID, Prompt: "hello", EveryMs: 1000, MaxRuns: 2, ForMs: time.Hour.Milliseconds()})
	if err != nil {
		t.Fatal(err)
	}
	if sc.ExpiresAt == nil || time.Until(*sc.ExpiresAt) > time.Hour {
		t.Fatalf("expires = %v", sc.ExpiresAt)
	}
	if got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed }); got.RunCount != 2 {
		t.Fatalf("loop = %+v", got)
	}
}

func TestStopLoop(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	sc, err := f.runner.StartLoop(protocol.LoopStartRequest{SessionID: ag.ID, Prompt: "hello", ForMs: time.Hour.Milliseconds()})
	if err != nil {
		t.Fatal(err)
	}
	if sc.EveryMs != protocol.DefaultLoopEvery.Milliseconds() || sc.MaxRuns != 0 {
		t.Fatalf("a loop that ends at a time has no run limit: %+v", sc)
	}
	stopped, err := f.runner.StopLoop(sc.ID)
	if err != nil || !stopped.Completed || stopped.NextRunAt != nil {
		t.Fatalf("stopped = %+v, %v", stopped, err)
	}
	// The run that was under way finishes and is counted.
	if got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 }); !got.Completed || got.LastStatus != protocol.ScheduleRunCompleted {
		t.Fatalf("after its last run: %+v", got)
	}
	other, err := f.runner.Create(protocol.Schedule{Name: "new session", Cron: "0 0 1 1 *", Prompt: "x", Provider: "demo", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.StopLoop(other.ID); err == nil {
		t.Fatal("a schedule that starts new sessions is no loop")
	}
	for _, req := range []protocol.LoopStartRequest{{Prompt: "x"}, {SessionID: ag.ID}, {SessionID: ag.ID, Prompt: "x", EveryMs: -1}, {SessionID: "se-none", Prompt: "x"}} {
		if _, err := f.runner.StartLoop(req); err == nil {
			t.Errorf("StartLoop(%+v) succeeded", req)
		}
	}
}
