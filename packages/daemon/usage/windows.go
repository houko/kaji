package usage

import "strconv"

// WindowName is the identity and vocabulary of a quota window derived from its length, independent of which response slot reported it.
type WindowName struct {
	ID         string
	Label      string
	ShortLabel string
}

var durationUnits = [4]struct {
	size  int64
	name  string
	short string
}{
	{86400, "-day", "d"},
	{3600, "-hour", "h"},
	{60, "-minute", "m"},
	{1, "-second", "s"},
}

// DurationWindow names a window by its reported length in seconds: 18000 is "five_hour", 604800 is "weekly", anything else is "<n>s" with a label in its largest whole unit. Mirrors windowFromReportedDuration in Paseo's plugin usage helpers so polled and observed windows share ids.
func DurationWindow(seconds int64) WindowName {
	switch seconds {
	case 18000:
		return WindowName{ID: "five_hour", Label: "5-hour", ShortLabel: "5h"}
	case 604800:
		return WindowName{ID: "weekly", Label: "Weekly", ShortLabel: "wk"}
	case 86400:
		return WindowName{ID: "86400s", Label: "1-day", ShortLabel: "1d"}
	case 3600:
		return WindowName{ID: "3600s", Label: "1-hour", ShortLabel: "1h"}
	case 7200:
		return WindowName{ID: "7200s", Label: "2-hour", ShortLabel: "2h"}
	case 300:
		return WindowName{ID: "300s", Label: "5-minute", ShortLabel: "5m"}
	case 60:
		return WindowName{ID: "60s", Label: "1-minute", ShortLabel: "1m"}
	}
	unit := durationUnits[len(durationUnits)-1]
	for _, u := range durationUnits {
		if seconds%u.size == 0 {
			unit = u
			break
		}
	}
	var buf [64]byte
	b := strconv.AppendInt(buf[:0], seconds, 10)
	b = append(b, 's')
	idEnd := len(b)
	b = strconv.AppendInt(b, seconds/unit.size, 10)
	b = append(b, unit.name...)
	lblEnd := len(b)
	b = strconv.AppendInt(b, seconds/unit.size, 10)
	b = append(b, unit.short...)
	s := string(b)
	return WindowName{ID: s[:idEnd], Label: s[idEnd:lblEnd], ShortLabel: s[lblEnd:]}
}

// ReportedWindow names a window from an optional reported duration: a positive duration uses DurationWindow, otherwise the provided neutral name. A non-empty scope prefixes the id and labels the way Paseo does for model- or feature-scoped limits.
func ReportedWindow(durationSeconds int64, unknown WindowName, scopeID, scopeLabel string) WindowName {
	name := unknown
	if durationSeconds > 0 {
		name = DurationWindow(durationSeconds)
	}
	if scopeID == "" {
		return name
	}
	short := scopeLabel
	if name.ShortLabel != "" {
		short += " " + name.ShortLabel
	}
	return WindowName{ID: scopeID + ":" + name.ID, Label: scopeLabel + " · " + name.Label, ShortLabel: short}
}
