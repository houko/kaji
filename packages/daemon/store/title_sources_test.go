//go:build !js

package store

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTitleSourceBackfill(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sessions := []struct {
		snap   protocol.SessionSnapshot
		prompt string
		want   protocol.TitleSource
	}{
		{protocol.SessionSnapshot{ID: "derived", Title: "Fix the retry test"}, "Fix the retry test\nwith backoff", protocol.TitleSourceAuto},
		{protocol.SessionSnapshot{ID: "cut", Title: protocol.DeriveSessionTitle(strings.Repeat("a", 60))}, strings.Repeat("a", 60), protocol.TitleSourceAuto},
		{protocol.SessionSnapshot{ID: "unprompted", Title: protocol.DefaultSessionTitle}, "", protocol.TitleSourceAuto},
		{protocol.SessionSnapshot{ID: "renamed", Title: "Billing work"}, "Fix the retry test", protocol.TitleSourceUser},
		{protocol.SessionSnapshot{ID: "named-unprompted", Title: "Release helper"}, "", protocol.TitleSourceUser},
		{protocol.SessionSnapshot{ID: "side", Title: "Side chat", SideChatOf: "derived"}, "", protocol.TitleSourceAuto},
		{protocol.SessionSnapshot{ID: "kept", Title: "Billing work", TitleSource: protocol.TitleSourceAuto}, "Fix the retry test", protocol.TitleSourceAuto},
	}
	for _, a := range sessions {
		if _, err := st.SaveSession(a.snap); err != nil {
			t.Fatal(err)
		}
		if a.prompt != "" {
			if _, err := st.AppendTimelineRow(a.snap.ID, 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: "turn-1", Text: a.prompt}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.AppendTimelineRow(a.snap.ID, 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: "turn-2", Text: "Billing work"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	workspaces := []struct {
		ws   protocol.Workspace
		want protocol.TitleSource
	}{
		{protocol.Workspace{ID: "branch", Title: "feat/retry", Branch: "feat/retry", Cwd: "/src/billing"}, protocol.TitleSourceAuto},
		{protocol.Workspace{ID: "dir", Title: "billing", Cwd: "/src/billing"}, protocol.TitleSourceAuto},
		{protocol.Workspace{ID: "cleared", Cwd: "/src/billing"}, protocol.TitleSourceAuto},
		{protocol.Workspace{ID: "named", Title: "Invoice retries", Branch: "feat/retry", Cwd: "/src/billing"}, protocol.TitleSourceUser},
	}
	for _, w := range workspaces {
		if _, err := st.SaveWorkspace(w.ws); err != nil {
			t.Fatal(err)
		}
	}

	if err := st.migrateTitleSources(); err != nil {
		t.Fatal(err)
	}
	for _, a := range sessions {
		got, _, err := st.GetSession(a.snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.TitleSource != a.want {
			t.Errorf("session %s: title source %q, want %q", a.snap.ID, got.TitleSource, a.want)
		}
	}
	for _, w := range workspaces {
		got, _, err := st.GetWorkspace(w.ws.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.TitleSource != w.want {
			t.Errorf("workspace %s: title source %q, want %q", w.ws.ID, got.TitleSource, w.want)
		}
	}

	// A second run leaves recorded sources alone.
	if _, err := st.db.Exec(`UPDATE sessions SET data = json_set(data, '$.title', 'Changed') WHERE id = 'derived'`); err != nil {
		t.Fatal(err)
	}
	if err := st.migrateTitleSources(); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := st.GetSession("derived"); got.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("second backfill changed a recorded source to %q", got.TitleSource)
	}
}

func TestFirstExchange(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if p, r, err := st.FirstExchange("none"); p != "" || r != "" || err != nil {
		t.Fatalf("FirstExchange of an unprompted session = %q, %q, %v", p, r, err)
	}
	for _, it := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, TurnID: "t1", Text: "Fix the parser"},
		{Type: protocol.TimelineReasoning, TurnID: "t1", Text: "thinking"},
		{Type: protocol.TimelineAssistantMessage, TurnID: "t1", Text: "Looked at "},
		{Type: protocol.TimelineToolCall, TurnID: "t1"},
		{Type: protocol.TimelineAssistantMessage, TurnID: "t1", Text: "lexer.go."},
		{Type: protocol.TimelineUserMessage, TurnID: "t2", Text: "Thanks"},
		{Type: protocol.TimelineAssistantMessage, TurnID: "t2", Text: "Welcome"},
	} {
		if _, err := st.AppendTimelineRow("ag", 1, it); err != nil {
			t.Fatal(err)
		}
	}
	p, r, err := st.FirstExchange("ag")
	if err != nil || p != "Fix the parser" || r != "Looked at lexer.go." {
		t.Fatalf("FirstExchange = %q, %q, %v", p, r, err)
	}
}
