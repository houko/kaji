//go:build !js

package cmdutil

import (
	"testing"
	"time"
)

func TestMuteFlags(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	if muted, until, err := MuteFlags("", false, now); err != nil || !muted || until != nil {
		t.Fatalf("indefinite: %v %v %v", muted, until, err)
	}
	if muted, until, err := MuteFlags("90m", false, now); err != nil || !muted || until == nil || !until.Equal(now.Add(90*time.Minute)) {
		t.Fatalf("for: %v %v %v", muted, until, err)
	}
	if muted, until, err := MuteFlags("", true, now); err != nil || muted || until != nil {
		t.Fatalf("off: %v %v %v", muted, until, err)
	}
	for _, bad := range []struct {
		forDur string
		off    bool
	}{{"1h", true}, {"soon", false}, {"-1h", false}} {
		if _, _, err := MuteFlags(bad.forDur, bad.off, now); err == nil {
			t.Errorf("expected an error for %+v", bad)
		}
	}
}
