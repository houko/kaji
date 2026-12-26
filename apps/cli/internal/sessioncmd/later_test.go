//go:build !js

package sessioncmd

import (
	"testing"
	"time"
)

func TestParseSendAt(t *testing.T) {
	now := time.Date(2026, 12, 31, 18, 30, 0, 0, time.UTC)
	for raw, want := range map[string]time.Time{
		"90m":                  now.Add(90 * time.Minute),
		"1d":                   now.Add(24 * time.Hour),
		"19:05":                time.Date(2026, 12, 31, 19, 5, 0, 0, time.UTC),
		"18:30":                time.Date(2027, 1, 1, 18, 30, 0, 0, time.UTC),
		"09:00":                time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC),
		"2027-01-02T03:04:05Z": time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
	} {
		got, err := parseSendAt(raw, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseSendAt(%q) = %v, %v, want %v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "soon", "25:00", "tomorrow"} {
		if got, err := parseSendAt(raw, now); err == nil {
			t.Errorf("parseSendAt(%q) = %v, want an error", raw, got)
		}
	}
}
