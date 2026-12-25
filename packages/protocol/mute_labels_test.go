package protocol

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMuteUntilAndIsMuted(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	hour := now.Add(time.Hour)
	if until, err := MuteUntil(true, &hour, now); err != nil || until == nil || !until.Equal(hour) {
		t.Fatalf("timed mute: %v %v", until, err)
	}
	if until, err := MuteUntil(true, nil, now); err != nil || until != nil {
		t.Fatalf("indefinite mute: %v %v", until, err)
	}
	if until, err := MuteUntil(false, &hour, now); err != nil || until != nil {
		t.Fatalf("unmute keeps no end: %v %v", until, err)
	}
	past, far := now.Add(-time.Minute), now.Add(MaxMuteAhead+time.Hour)
	for _, bad := range []*time.Time{&past, &far} {
		if _, err := MuteUntil(true, bad, now); err == nil {
			t.Errorf("expected an error for %v", bad)
		}
	}
	w := Workspace{Muted: true, MutedUntil: &hour}
	if !w.IsMuted(now) || w.MuteExpired(now) {
		t.Fatal("a running mute is muted")
	}
	if later := hour.Add(time.Second); w.IsMuted(later) || !w.MuteExpired(later) {
		t.Fatal("an ended mute no longer counts")
	}
	if a := (SessionSnapshot{Muted: true}); !a.IsMuted(now) {
		t.Fatal("an indefinite session mute is muted")
	}
}

func TestShouldDeliverMuted(t *testing.T) {
	p := DefaultNotificationPreferences()
	p.Events.SessionFinished = true
	if !p.MutedAllowUrgent {
		t.Fatal("prompts of muted workspaces notify by default")
	}
	cases := []struct {
		kind NotificationKind
		want bool
	}{
		{NotificationKind{Kind: "session", Reason: AttentionFinished}, true},
		{NotificationKind{Kind: "session", Reason: AttentionFinished, Muted: true}, false},
		{NotificationKind{Kind: "session", Reason: AttentionError, Muted: true}, false},
		{NotificationKind{Kind: "session", Reason: AttentionPermission, Muted: true}, true},
		{NotificationKind{Kind: "terminal", Reason: TerminalAttentionNeedsInput, Muted: true}, true},
		{NotificationKind{Kind: "terminal", Reason: TerminalAttentionFinished, Muted: true}, false},
	}
	for _, c := range cases {
		if got := p.ShouldDeliver(c.kind); got != c.want {
			t.Errorf("%+v: got %v", c.kind, got)
		}
	}
	p.MutedAllowUrgent = false
	if p.ShouldDeliver(NotificationKind{Kind: "session", Reason: AttentionPermission, Muted: true}) {
		t.Fatal("MutedAllowUrgent off silences muted prompts")
	}
	if !ParseNotificationPreferences([]byte(`{"enabled":true}`)).MutedAllowUrgent || ParseNotificationPreferences([]byte(`{"mutedAllowUrgent":false}`)).MutedAllowUrgent {
		t.Fatal("mutedAllowUrgent parsing")
	}
}

func TestNormalizeLabelNamesAndColors(t *testing.T) {
	got, err := NormalizeLabelNames([]string{" Backend ", "backend", "Needs   Review", "BUG"})
	if err != nil || !slices.Equal(got, []string{"backend", "needs review", "bug"}) {
		t.Fatalf("normalize: %v %v", got, err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("a", MaxLabelNameRunes+1)} {
		if _, err := NormalizeLabelName(bad); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
	if c := NextLabelColor([]WorkspaceLabel{{Color: "violet"}, {Color: "sky"}}); c != "emerald" {
		t.Fatalf("next unused colour: %s", c)
	}
	full := make([]WorkspaceLabel, 0, len(ColorTokens)+1)
	for _, c := range ColorTokens {
		full = append(full, WorkspaceLabel{Color: c})
	}
	full = append(full, WorkspaceLabel{Color: "violet"})
	if c := NextLabelColor(full); !ValidColorToken(c) {
		t.Fatalf("rotating colour: %s", c)
	}
}

func TestWorkspaceTint(t *testing.T) {
	projects := []Project{{ID: "p1", IconColor: "teal"}, {ID: "p2", IconColor: "#123456"}}
	if got := WorkspaceTint(Workspace{ProjectID: "p1", Color: "red"}, projects); got != "red" {
		t.Fatalf("own colour: %s", got)
	}
	if got := WorkspaceTint(Workspace{ProjectID: "p1"}, projects); got != "teal" {
		t.Fatalf("project colour: %s", got)
	}
	if got := WorkspaceTint(Workspace{ProjectID: "p2"}, projects); got != "" {
		t.Fatalf("a non-palette project colour: %s", got)
	}
}

func TestFinishedNotificationText(t *testing.T) {
	if got := WorkspaceSessionTitle("Payments API", "Fix refunds"); got != "Payments API · Fix refunds" {
		t.Fatalf("title: %q", got)
	}
	if got := WorkspaceSessionTitle(" ", "Fix refunds"); got != "Fix refunds" {
		t.Fatalf("title without a workspace: %q", got)
	}
	start := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	reply := "**Fixed** the refund retry. Also cleaned up the tests and docs."
	if got := FinishedNotificationBody(nil, start, reply); got != "Fixed the refund retry." {
		t.Fatalf("first sentence: %q", got)
	}
	during, before := start.Add(time.Minute), start.Add(-time.Minute)
	ws := &Workspace{Comment: "Retries reproduced; testing the fix", CommentUpdatedAt: &during}
	if got := FinishedNotificationBody(ws, start, reply); got != ws.Comment {
		t.Fatalf("status during the turn: %q", got)
	}
	ws.CommentUpdatedAt = &before
	if got := FinishedNotificationBody(ws, start, reply); got != "Fixed the refund retry." {
		t.Fatalf("stale status: %q", got)
	}
	if got := FinishedNotificationBody(ws, time.Time{}, reply); got != "Fixed the refund retry." {
		t.Fatalf("unknown turn start: %q", got)
	}
	long := strings.Repeat("word ", 60) + "end."
	if got := FinishedNotificationBody(nil, start, long); utf8.RuneCountInString(got) != FinishedNotificationBodyRunes || !strings.HasSuffix(got, "…") {
		t.Fatalf("clipped body: %d %q", utf8.RuneCountInString(got), got)
	}
	if got := FirstSentence("修复了退款重试。还更新了文档。"); got != "修复了退款重试。" {
		t.Fatalf("CJK sentence: %q", got)
	}
}
