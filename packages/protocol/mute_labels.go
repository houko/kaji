package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/sentences"
)

// Notification mute, workspace tint and name-based label edits (Amp thread mute, colour and labels; Alma tab mute): a muted workspace or session stays listed but stops notifying, a workspace carries a palette colour, and sessions, plugins and the CLI add or remove labels by name.
const (
	MsgWorkspaceMuteSetReq     = "workspace.mute.set.request"
	MsgWorkspaceMuteSetResp    = "workspace.mute.set.response"
	MsgSessionMuteSetReq       = "session.mute.set.request"
	MsgSessionMuteSetResp      = "session.mute.set.response"
	MsgWorkspaceColorSetReq    = "workspace.color.set.request"
	MsgWorkspaceColorSetResp   = "workspace.color.set.response"
	MsgWorkspaceLabelsEditReq  = "workspace.labels.edit.request"
	MsgWorkspaceLabelsEditResp = "workspace.labels.edit.response"
)

// MaxMuteAhead bounds a timed mute, as a snooze is bounded; a longer mute is an indefinite one.
const MaxMuteAhead = MaxSnoozeAhead

// WorkspaceMuteRequest mutes a workspace's notifications until Until (indefinitely when nil), or unmutes it when Muted is false.
type WorkspaceMuteRequest struct {
	WorkspaceID string     `json:"workspaceId"`
	Muted       bool       `json:"muted"`
	Until       *time.Time `json:"until,omitempty"`
}

// SessionMuteRequest mutes one session's notifications until Until (indefinitely when nil), or unmutes it when Muted is false.
type SessionMuteRequest struct {
	SessionID string     `json:"sessionId"`
	Muted     bool       `json:"muted"`
	Until     *time.Time `json:"until,omitempty"`
}

// MuteUntil validates a mute request at now and returns the end time to store: nil for an indefinite mute or an unmute.
func MuteUntil(muted bool, until *time.Time, now time.Time) (*time.Time, error) {
	switch {
	case !muted, until == nil:
		return nil, nil
	case !until.After(now):
		return nil, errors.New("mute end is in the past")
	case until.Sub(now) > MaxMuteAhead:
		return nil, errors.New("mute end is more than a year ahead; mute without an end instead")
	}
	t := until.UTC()
	return &t, nil
}

// mutedAt reports whether a mute flag with an optional end is in force at now.
func mutedAt(muted bool, until *time.Time, now time.Time) bool {
	return muted && (until == nil || until.After(now))
}

// IsMuted reports whether the workspace's notifications are muted at now; a mute whose end has passed no longer counts.
func (w Workspace) IsMuted(now time.Time) bool { return mutedAt(w.Muted, w.MutedUntil, now) }

// MuteExpired reports whether the workspace still carries a mute whose end has passed, which the daemon clears on its next check.
func (w Workspace) MuteExpired(now time.Time) bool { return w.Muted && !w.IsMuted(now) }

// IsMuted reports whether the session's notifications are muted at now; a mute whose end has passed no longer counts.
func (a SessionSnapshot) IsMuted(now time.Time) bool { return mutedAt(a.Muted, a.MutedUntil, now) }

// MuteExpired reports whether the session still carries a mute whose end has passed.
func (a SessionSnapshot) MuteExpired(now time.Time) bool { return a.Muted && !a.IsMuted(now) }

// NotificationUrgent reports whether an attention event waits on the user (a permission or question prompt, a terminal asking for input), which a muted workspace or session still notifies about while NotificationPreferences.MutedAllowUrgent is on.
func (k NotificationKind) NotificationUrgent() bool {
	switch k.Kind {
	case "session":
		return k.Reason == AttentionPermission
	case "terminal":
		return k.Reason == TerminalAttentionNeedsInput
	}
	return false
}

// --- Workspace tint ---

// ColorTokens is the palette a workspace tint, a project icon colour and a label colour are chosen from: Paseo's ten contrast-balanced identity colours. Clients map each token to their own light and dark shades.
var ColorTokens = []string{"violet", "sky", "emerald", "orange", "pink", "indigo", "teal", "red", "amber", "blue"}

// ValidColorToken reports whether c names a palette colour.
func ValidColorToken(c string) bool { return slices.Contains(ColorTokens, c) }

// WorkspaceColorRequest sets a workspace's tint to a palette token, or clears it when Color is empty.
type WorkspaceColorRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Color       string `json:"color"`
}

// WorkspaceTint is the palette token a workspace is tinted with: its own colour, else its project's icon colour, else "" for none.
func WorkspaceTint(w Workspace, projects []Project) string {
	if ValidColorToken(w.Color) {
		return w.Color
	}
	for _, p := range projects {
		if p.ID == w.ProjectID && w.ProjectID != "" && ValidColorToken(p.IconColor) {
			return p.IconColor
		}
	}
	return ""
}

// --- Name-based label edits ---

// MaxLabelNameRunes bounds a label name a session, plugin or the CLI creates.
const MaxLabelNameRunes = 40

// WorkspaceLabelsEditRequest adds and removes a workspace's labels by name. Names are trimmed and lowercased; an added name no label has yet creates one with a palette colour.
type WorkspaceLabelsEditRequest struct {
	WorkspaceID string   `json:"workspaceId"`
	Add         []string `json:"add,omitempty"`
	Remove      []string `json:"remove,omitempty"`
}

// WorkspaceLabelsEditResponse is the saved workspace, the labels the edit created, and the workspace's labels by name.
type WorkspaceLabelsEditResponse struct {
	Workspace Workspace        `json:"workspace"`
	Created   []WorkspaceLabel `json:"created,omitempty"`
	Labels    []string         `json:"labels"`
}

// NormalizeLabelName trims and lowercases a label name and collapses its inner whitespace, rejecting an empty or overlong one.
func NormalizeLabelName(name string) (string, error) {
	n := strings.ToLower(strings.Join(strings.Fields(name), " "))
	switch {
	case n == "":
		return "", errors.New("label name is empty")
	case utf8.RuneCountInString(n) > MaxLabelNameRunes:
		return "", fmt.Errorf("label name %q exceeds %d characters", n, MaxLabelNameRunes)
	}
	return n, nil
}

// NormalizeLabelNames normalizes and de-duplicates names, keeping their first-seen order.
func NormalizeLabelNames(names []string) ([]string, error) {
	out := make([]string, 0, len(names))
	for _, raw := range names {
		n, err := NormalizeLabelName(raw)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// NextLabelColor picks the colour for a new label: the first palette colour no existing label uses, else the palette in turn.
func NextLabelColor(existing []WorkspaceLabel) string {
	used := make(map[string]bool, len(existing))
	for _, l := range existing {
		used[l.Color] = true
	}
	for _, c := range ColorTokens {
		if !used[c] {
			return c
		}
	}
	return ColorTokens[len(existing)%len(ColorTokens)]
}

// --- Finished notification text ---

// FinishedNotificationBodyRunes bounds the sentence a finished notification shows from the session's last reply.
const FinishedNotificationBodyRunes = 140

// WorkspaceSessionTitle is a finished notification's title: "<workspace> · <session>", either part alone when the other is empty.
func WorkspaceSessionTitle(workspaceTitle, sessionTitle string) string {
	w, a := strings.TrimSpace(workspaceTitle), strings.TrimSpace(sessionTitle)
	switch {
	case w == "":
		return a
	case a == "":
		return w
	}
	return w + " · " + a
}

// FinishedNotificationBody is what a finished notification says: the workspace's session-written status when it changed during the turn that just ended (turnStartedAt; zero when unknown), else the first sentence of the session's last reply, cut to FinishedNotificationBodyRunes. It returns "" when neither has text.
func FinishedNotificationBody(ws *Workspace, turnStartedAt time.Time, assistantMessage string) string {
	if ws != nil && ws.Comment != "" && ws.CommentUpdatedAt != nil && !turnStartedAt.IsZero() && !ws.CommentUpdatedAt.Before(turnStartedAt) {
		return clipRunes(strings.Join(strings.Fields(ws.Comment), " "), FinishedNotificationBodyRunes)
	}
	return clipRunes(FirstSentence(PlainMarkdown(assistantMessage)), FinishedNotificationBodyRunes)
}

// FirstSentence returns text's first sentence by Unicode sentence boundaries (UAX #29), trimmed.
func FirstSentence(text string) string {
	tokens := sentences.FromString(strings.TrimSpace(text))
	for tokens.Next() {
		if s := strings.TrimSpace(tokens.Value()); s != "" {
			return s
		}
	}
	return ""
}

// clipRunes cuts s to at most n runes, ending a cut one with an ellipsis.
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimRight(string(r[:n-1]), " ") + "…"
}
