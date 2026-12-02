package usage

import "fmt"

// WindowName is the identity and vocabulary of a quota window derived from its length, independent of which response slot reported it.
type WindowName struct {
	ID         string
	Label      string
	ShortLabel string
}

// DurationWindow names a window by its reported length in seconds: 18000 is "five_hour", 604800 is "weekly", anything else is "<n>s" with a label in its largest whole unit. Mirrors windowFromReportedDuration in Paseo's plugin usage helpers so polled and observed windows share ids.
func DurationWindow(seconds int64) WindowName {
	if seconds == 604800 {
		return WindowName{ID: "weekly", Label: "Weekly", ShortLabel: "wk"}
	}
	id := fmt.Sprintf("%ds", seconds)
	if seconds == 18000 {
		id = "five_hour"
	}
	units := []struct {
		size  int64
		name  string
		short string
	}{{86400, "day", "d"}, {3600, "hour", "h"}, {60, "minute", "m"}, {1, "second", "s"}}
	unit := units[len(units)-1]
	for _, u := range units {
		if seconds%u.size == 0 {
			unit = u
			break
		}
	}
	amount := seconds / unit.size
	return WindowName{ID: id, Label: fmt.Sprintf("%d-%s", amount, unit.name), ShortLabel: fmt.Sprintf("%d%s", amount, unit.short)}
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
