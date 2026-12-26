package protocol

import (
	"testing"
	"time"
)

func TestParseRunTime(t *testing.T) {
	tokyo := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 12, 26, 10, 30, 0, 0, tokyo)
	for in, want := range map[string]time.Time{
		"2h":                   now.Add(2 * time.Hour),
		"in 1d":                now.Add(24 * time.Hour),
		"11:00":                time.Date(2026, 12, 26, 11, 0, 0, 0, tokyo),
		"9:00":                 time.Date(2026, 12, 27, 9, 0, 0, 0, tokyo),
		"10:30":                time.Date(2026, 12, 27, 10, 30, 0, 0, tokyo),
		"2027-01-02 09:00":     time.Date(2027, 1, 2, 9, 0, 0, 0, tokyo),
		"2027-01-02T09:00":     time.Date(2027, 1, 2, 9, 0, 0, 0, tokyo),
		"2027-01-02T09:00:00Z": time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC),
	} {
		if got, err := ParseRunTime(in, now, tokyo); err != nil || !got.Equal(want) {
			t.Errorf("ParseRunTime(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "tomorrow", "25:00", "2026-12-26 10:30", "-2h", "0 9 * * *"} {
		if got, err := ParseRunTime(bad, now, tokyo); err == nil {
			t.Errorf("ParseRunTime(%q) = %v", bad, got)
		}
	}
}

func TestOneTimeScheduleHasItsOwnCadence(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 0, 0, 0, time.Local)
	sc := Schedule{At: &at}
	if sc.EventOnly() || sc.CadenceLabel() != "once at 2027-01-02 09:00" {
		t.Fatalf("event only %v, label %q", sc.EventOnly(), sc.CadenceLabel())
	}
}

func TestParseTimeLimit(t *testing.T) {
	if n, err := ParseTimeLimit("1h30m"); err != nil || n != 90 {
		t.Fatalf("1h30m = %d, %v", n, err)
	}
	if n, err := ParseTimeLimit(" 45 "); err != nil || n != 45 {
		t.Fatalf("a number alone = %d, %v", n, err)
	}
	for _, bad := range []string{"", "0", "-5", "30s", "8d", "x"} {
		if n, err := ParseTimeLimit(bad); err == nil {
			t.Errorf("ParseTimeLimit(%q) = %d", bad, n)
		}
	}
}
