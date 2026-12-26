//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLISchedulesOnceAtATime(t *testing.T) {
	d := startCLIDaemon(t)
	at := time.Now().Add(48 * time.Hour).Truncate(time.Minute)
	sc := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "create", "hello", "--provider", "demo", "--cwd", t.TempDir(), "--at", at.Format("2006-01-02 15:04"), "--time-limit", "45m")
	if sc.At == nil || !sc.At.Equal(at) || sc.TimeLimitMinutes != 45 || sc.Cron != "" || sc.NextRunAt == nil {
		t.Fatalf("created %+v", sc)
	}
	sc = cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "update", sc.ID, "--at", "09:00", "--timezone", "Asia/Tokyo", "--time-limit", "0")
	if sc.At == nil || sc.At.UTC().Hour() != 0 || sc.At.Minute() != 0 || sc.TimeLimitMinutes != 0 {
		t.Fatalf("another time: %+v", sc)
	}
	sc = cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "update", sc.ID, "--every", "1d")
	if sc.At != nil || sc.EveryMs != (24*time.Hour).Milliseconds() {
		t.Fatalf("a cadence after a time: %+v", sc)
	}
}
