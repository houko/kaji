package protocol

import (
	"testing"
	"time"
)

func TestParseLoop(t *testing.T) {
	for _, c := range []struct {
		args, prompt string
		every        time.Duration
	}{
		{"10m check the deploy", "check the deploy", 10 * time.Minute},
		{"1h30m  fix one warning\nand commit", "fix one warning\nand commit", 90 * time.Minute},
		{"check the deploy", "check the deploy", 0},
		{"3 tests still fail", "3 tests still fail", 0},
		{"10m", "10m", 0},
		{"", "", 0},
	} {
		if every, prompt := ParseLoop(c.args); every != c.every || prompt != c.prompt {
			t.Errorf("ParseLoop(%q) = %v, %q; want %v, %q", c.args, every, prompt, c.every, c.prompt)
		}
	}
}

func TestSessionLoops(t *testing.T) {
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	list := []Schedule{
		{ID: "late", TargetSessionID: "s", EveryMs: 1000, CreatedAt: at.Add(time.Hour)},
		{ID: "early", TargetSessionID: "s", Cron: "0 9 * * *", Paused: true, CreatedAt: at},
		{ID: "ended", TargetSessionID: "s", EveryMs: 1000, Completed: true},
		{ID: "once", TargetSessionID: "s", At: &at},
		{ID: "event", TargetSessionID: "s", Webhook: &ScheduleWebhookTrigger{}},
		{ID: "other", TargetSessionID: "t", EveryMs: 1000},
		{ID: "new-session", EveryMs: 1000},
	}
	got := SessionLoops(list, "s")
	if len(got) != 2 || got[0].ID != "early" || got[1].ID != "late" {
		t.Fatalf("loops = %+v", got)
	}
	if got := SessionLoops(list, ""); got != nil {
		t.Fatalf("no session has loops: %+v", got)
	}
}
