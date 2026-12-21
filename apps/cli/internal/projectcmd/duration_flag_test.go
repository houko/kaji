//go:build !js

package projectcmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
)

func TestParseDurationFlagDayUnits(t *testing.T) {
	for in, want := range map[string]time.Duration{"1d12h": 36 * time.Hour, "2d": 48 * time.Hour, "90": 90 * time.Second} {
		if got, err := cmdutil.ParseDurationFlag("--timeout", in); err != nil || got != want {
			t.Fatalf("parseDurationFlag(%q) = %v %v", in, got, err)
		}
	}
	if _, err := cmdutil.ParseDurationFlag("--timeout", "-1d"); err == nil {
		t.Fatal("expected error for negative duration")
	}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	req, err := snoozeRequest("ws1", "1d", false, false, now)
	if err != nil || req.Until == nil || !req.Until.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("snooze 1d = %+v %v", req, err)
	}
}
