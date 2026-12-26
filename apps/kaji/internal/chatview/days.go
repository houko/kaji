package chatview

import "time"

// DayBreaks finds the entries that begin another day of loc than the entry before them, by their keys, each with its time. A conversation of one day has none.
func DayBreaks(entries []Entry, loc *time.Location) map[string]time.Time {
	var breaks map[string]time.Time
	// The day of the last entry with a time runs from midnight to midnight, so most entries need no calendar.
	var from, to time.Time
	for i := range entries {
		e := &entries[i]
		at := e.Row.Timestamp
		if len(e.Calls) > 0 {
			at = e.Calls[0].Timestamp
		}
		if at.IsZero() || !at.Before(from) && at.Before(to) {
			continue
		}
		if !to.IsZero() && !at.Before(to) {
			if breaks == nil {
				breaks = map[string]time.Time{}
			}
			breaks[e.Key] = at
		}
		year, month, day := at.In(loc).Date()
		from, to = time.Date(year, month, day, 0, 0, 0, 0, loc), time.Date(year, month, day+1, 0, 0, 0, 0, loc)
	}
	return breaks
}
