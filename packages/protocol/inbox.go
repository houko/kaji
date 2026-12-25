package protocol

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Workspace snooze (Cindy task inbox, T3 Code thread snooze): a snoozed workspace leaves the inbox's Needs you section until its wake time, or until something that needs the user wakes it early.
const (
	MsgWorkspaceSnoozeReq  = "workspace.snooze.set.request"
	MsgWorkspaceSnoozeResp = "workspace.snooze.set.response"
)

// SnoozeIndefinite is the wake time stored for a workspace snoozed until woken: it never passes, so only new input, a question, a permission prompt, an error, archiving or an explicit wake bring the workspace back.
var SnoozeIndefinite = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)

// MaxSnoozeAhead bounds a timed snooze, as Cindy's custom picker offers dates within a year.
const MaxSnoozeAhead = 366 * 24 * time.Hour

// WorkspaceSnoozeRequest snoozes a workspace until Until, until woken (Indefinite), or wakes it (Clear).
type WorkspaceSnoozeRequest struct {
	WorkspaceID string     `json:"workspaceId"`
	Until       *time.Time `json:"until,omitempty"`
	Indefinite  bool       `json:"indefinite,omitempty"`
	Clear       bool       `json:"clear,omitempty"`
}

// WakeTime validates the request at now and returns the wake time to store, nil when the request wakes the workspace.
func (r WorkspaceSnoozeRequest) WakeTime(now time.Time) (*time.Time, error) {
	switch {
	case r.Clear:
		return nil, nil
	case r.Indefinite:
		t := SnoozeIndefinite
		return &t, nil
	case r.Until == nil:
		return nil, errors.New("until, indefinite or clear is required")
	case !r.Until.After(now):
		return nil, errors.New("snooze time is in the past")
	case r.Until.Sub(now) > MaxSnoozeAhead:
		return nil, errors.New("snooze time is more than a year ahead")
	}
	t := r.Until.UTC()
	return &t, nil
}

// IsSnoozed reports whether the workspace is snoozed at now; an archived workspace never is.
func (w Workspace) IsSnoozed(now time.Time) bool {
	return !w.Archived && w.SnoozedUntil != nil && w.SnoozedUntil.After(now)
}

// IsSnoozeIndefinite reports whether a stored wake time means "until woken".
func IsSnoozeIndefinite(t *time.Time) bool { return t != nil && !t.Before(SnoozeIndefinite) }

// PreviewMaxRunes is how much of a message SessionSnapshot.LastUserText and LastAssistantText keep.
const PreviewMaxRunes = 280

// PreviewText is s on one line, whitespace runs collapsed, cut to PreviewMaxRunes with an ellipsis.
func PreviewText(s string) string {
	s = collapseWhitespace(s)
	if len(s) <= PreviewMaxRunes || utf8.RuneCountInString(s) <= PreviewMaxRunes {
		return s
	}
	cutAt := 0
	runes := 0
	for i := range s {
		if runes == PreviewMaxRunes-1 {
			cutAt = i
			break
		}
		runes++
	}
	return strings.TrimRight(s[:cutAt], " ") + "…"
}
