package protocol

import (
	"testing"
	"time"
)

func TestParseDurationDayUnits(t *testing.T) {
	cases := map[string]time.Duration{
		"90s":      90 * time.Second,
		"1h30m":    90 * time.Minute,
		"2d":       48 * time.Hour,
		"1.5d":     36 * time.Hour,
		"1d12h":    36 * time.Hour,
		"2w":       14 * 24 * time.Hour,
		" 1D2H ":   26 * time.Hour,
		"-1d":      -24 * time.Hour,
		"0":        0,
		"500ms":    500 * time.Millisecond,
		"1w2d3h4m": (9*24+3)*time.Hour + 4*time.Minute,
	}
	for in, want := range cases {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Fatalf("ParseDuration(%q) = %v %v, want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "d", "1y", "1.5", "abc", "1d 12h"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Fatalf("ParseDuration(%q) accepted", bad)
		}
	}
}

func TestParseEveryDurationCombinedDays(t *testing.T) {
	if d, err := ParseEveryDuration("1d12h"); err != nil || d != 36*time.Hour {
		t.Fatalf("1d12h = %v %v", d, err)
	}
	for _, bad := range []string{"", "  ", "0s", "-2d"} {
		if _, err := ParseEveryDuration(bad); err == nil {
			t.Fatalf("ParseEveryDuration(%q) accepted", bad)
		}
	}
}
