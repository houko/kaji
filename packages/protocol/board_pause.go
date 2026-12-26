package protocol

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	dayMinutes = 24 * 60
	// maxPauseRanges bounds how many ranges pause hours have.
	maxPauseRanges = 24
)

// pauseRange is one range of pause hours in minutes of the day, [from, to). One that ends before it starts runs past midnight.
type pauseRange struct{ from, to int }

// pauseSigns puts what input methods write for the signs of a range into the usual ones.
var pauseSigns = strings.NewReplacer("：", ":", "–", "-", "—", "-", "－", "-", "−", "-", "~", "-", "～", "-", "〜", "-", "，", ",", "、", ",", ";", ",", "；", ",", "\n", ",")

var (
	pauseDash  = regexp.MustCompile(`\s*-\s*`)
	pauseEntry = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?-(\d{1,2})(?::(\d{2}))?$`)
)

// NormalizePauseHours reads the hours of the day in which a board's auto-run starts nothing, such as "14-18, 22:30-6", and returns them as BoardAutoRun.Pause holds them. Empty means none.
func NormalizePauseHours(s string) (string, error) {
	ranges, err := parsePauseHours(s)
	if err != nil {
		return "", err
	}
	out := make([]string, len(ranges))
	for i, r := range ranges {
		out[i] = fmt.Sprintf("%02d:%02d-%02d:%02d", r.from/60, r.from%60, r.to/60, r.to%60)
	}
	return strings.Join(out, ", "), nil
}

func parsePauseHours(s string) ([]pauseRange, error) {
	s = strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return '0' + r - '０'
		}
		return r
	}, pauseSigns.Replace(s))
	var out []pauseRange
	var covered [dayMinutes]bool
	for _, part := range strings.FieldsFunc(pauseDash.ReplaceAllString(s, "-"), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\r' || r == '　' }) {
		m := pauseEntry.FindStringSubmatch(part)
		if m == nil {
			return nil, fmt.Errorf("%q is not a range of hours, which looks like 14:00-18:00", part)
		}
		from, ok := clockMinutes(m[1], m[2])
		to, okTo := clockMinutes(m[3], m[4])
		if !ok || !okTo || from == to {
			return nil, fmt.Errorf("%q is not a range of hours, which looks like 14:00-18:00", part)
		}
		out = append(out, pauseRange{from, to})
		for i := from; i != to; i = (i + 1) % dayMinutes {
			covered[i] = true
		}
	}
	if len(out) > maxPauseRanges {
		return nil, fmt.Errorf("pause hours have at most %d ranges", maxPauseRanges)
	}
	for _, c := range covered {
		if !c {
			return out, nil
		}
	}
	return nil, fmt.Errorf("the pause hours cover the whole day; turn auto-run off instead")
}

// clockMinutes is the minute of the day of a clock time, where 24:00 is midnight.
func clockMinutes(hour, minute string) (int, bool) {
	h, _ := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	if h > 24 || m > 59 || h == 24 && m > 0 {
		return 0, false
	}
	return (h*60 + m) % dayMinutes, true
}

// PauseEnd is when auto-run may start cards again, for a time at within the pause hours, which are read in at's time zone. It is zero outside of them.
func (a BoardAutoRun) PauseEnd(at time.Time) time.Time {
	if a.Pause == "" {
		return time.Time{}
	}
	ranges, err := parsePauseHours(a.Pause)
	if err != nil {
		return time.Time{}
	}
	var end time.Time
	// Ranges can meet or overlap, so the end of one may lie in the next. They leave some time of the day free, which ends the walk.
	for t, moved := at, true; moved; {
		moved = false
		now := t.Hour()*60 + t.Minute()
		for _, r := range ranges {
			days := 0
			switch {
			case r.from < r.to:
				if now < r.from || now >= r.to {
					continue
				}
			case now >= r.from:
				days = 1
			case now >= r.to:
				continue
			}
			next := time.Date(t.Year(), t.Month(), t.Day()+days, r.to/60, r.to%60, 0, 0, t.Location())
			if next.After(t) {
				t, end, moved = next, next, true
				break
			}
		}
	}
	return end
}
