//go:build !js

package projectcmd

import (
	"testing"
	"time"
)

func TestSnoozeRequest(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	req, err := snoozeRequest("ws-1", "3h", false, false, now)
	if err != nil || req.Until == nil || !req.Until.Equal(now.Add(3*time.Hour)) || req.WorkspaceID != "ws-1" {
		t.Fatalf("duration: %+v %v", req, err)
	}
	req, err = snoozeRequest("ws-1", "2026-12-04T09:00:00+09:00", false, false, now)
	if err != nil || req.Until == nil || !req.Until.Equal(time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("timestamp: %+v %v", req, err)
	}
	if req, err = snoozeRequest("ws-1", "", true, false, now); err != nil || !req.Indefinite || req.Until != nil {
		t.Fatalf("indefinite: %+v %v", req, err)
	}
	if req, err = snoozeRequest("ws-1", "", false, true, now); err != nil || !req.Clear {
		t.Fatalf("clear: %+v %v", req, err)
	}
	for _, bad := range []struct {
		until            string
		indefinite, wake bool
	}{{"", false, false}, {"3h", true, false}, {"", true, true}, {"tomorrow", false, false}} {
		if _, err := snoozeRequest("ws-1", bad.until, bad.indefinite, bad.wake, now); err == nil {
			t.Errorf("expected an error for %+v", bad)
		}
	}
}
