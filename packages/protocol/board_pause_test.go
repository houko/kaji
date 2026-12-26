package protocol

import (
	"testing"
	"time"
)

func TestNormalizePauseHours(t *testing.T) {
	for in, want := range map[string]string{
		"":                     "",
		"  ":                   "",
		"14-18":                "14:00-18:00",
		"14:00-18:00, 22:30-6": "14:00-18:00, 22:30-06:00",
		"9 - 12 13:30 – 17":    "09:00-12:00, 13:30-17:00",
		"１４：００—１８：００；２２−６": "14:00-18:00, 22:00-06:00",
		"１４：００～１８：００、２２〜６": "14:00-18:00, 22:00-06:00",
		"20-24;0-2":   "20:00-00:00, 00:00-02:00",
		"14":          "!",
		"14-14":       "!",
		"0-24":        "!",
		"25-3":        "!",
		"24:30-3":     "!",
		"14:60-18":    "!",
		"at night":    "!",
		"0-12, 12-24": "!",
		"-":           "!",
		"14-18-20":    "!",
		"1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2,1-2": "!",
	} {
		got, err := NormalizePauseHours(in)
		if want == "!" {
			if err == nil {
				t.Errorf("%q was read as %q", in, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q = %q, %v, want %q", in, got, err, want)
		}
		if again, err := NormalizePauseHours(got); err != nil || again != got {
			t.Errorf("%q does not stay as it is: %q, %v", got, again, err)
		}
	}
}

func TestPauseEnd(t *testing.T) {
	tokyo := time.FixedZone("JST", 9*60*60)
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, tokyo) }
	for _, c := range []struct {
		pause    string
		now, end time.Time
	}{
		{"", at(1, 12, 0), time.Time{}},
		{"14:00-18:00", at(1, 13, 59), time.Time{}},
		{"14:00-18:00", at(1, 14, 0), at(1, 18, 0)},
		{"14:00-18:00", at(1, 17, 59), at(1, 18, 0)},
		{"14:00-18:00", at(1, 18, 0), time.Time{}},
		{"22:00-06:00", at(31, 23, 30), at(32, 6, 0)},
		{"22:00-06:00", at(1, 3, 0), at(1, 6, 0)},
		{"22:00-06:00", at(1, 12, 0), time.Time{}},
		{"20:00-00:00, 00:00-02:00", at(1, 21, 0), at(2, 2, 0)},
		{"13:00-15:00, 14:00-18:00", at(1, 13, 0), at(1, 18, 0)},
		{"nonsense", at(1, 13, 0), time.Time{}},
	} {
		if got := (BoardAutoRun{Pause: c.pause}).PauseEnd(c.now); !got.Equal(c.end) {
			t.Errorf("%q at %v ends %v, want %v", c.pause, c.now, got, c.end)
		}
	}
	// The night the clocks go forward has no 02:30, and the pause still ends.
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	now := time.Date(2026, 3, 29, 1, 0, 0, 0, berlin)
	if got := (BoardAutoRun{Pause: "00:00-02:30"}).PauseEnd(now); !got.After(now) || got.Sub(now) > 2*time.Hour {
		t.Errorf("the pause ends %v", got)
	}
}
