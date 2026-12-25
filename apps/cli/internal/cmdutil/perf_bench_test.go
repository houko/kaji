//go:build !js

package cmdutil

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchmarkSessions(n int) []protocol.SessionSnapshot {
	now := time.Now()
	out := make([]protocol.SessionSnapshot, n)
	for i := range out {
		out[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%06d", i),
			WorkspaceID: fmt.Sprintf("ws-%04d", i%20),
			Provider:    "claude",
			Model:       "claude-sonnet-4-5",
			Title:       fmt.Sprintf("Refactor service module %d and update integration tests", i),
			Status:      protocol.SessionStatusIdle,
			Activity:    protocol.ActivityIdle,
			Cwd:         fmt.Sprintf("/Users/developer/workspace/project/worktree-%d", i%20),
			CreatedAt:   now,
			Labels:      map[string]string{"team": "platform", "env": "dev"},
		}
	}
	return out
}

func BenchmarkQuietIDsStructSlice(b *testing.B) {
	sessions := makeBenchmarkSessions(200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ids := quietIDs(sessions)
		if len(ids) != 200 {
			b.Fatalf("got %d ids", len(ids))
		}
	}
}

func BenchmarkQuietIDsSingleStruct(b *testing.B) {
	resp := protocol.SessionReloadResponse{Session: makeBenchmarkSessions(1)[0]}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ids := quietIDs(resp)
		if len(ids) != 1 {
			b.Fatalf("got %d ids", len(ids))
		}
	}
}

func BenchmarkWriteTable(b *testing.B) {
	headers := []string{"SESSION ID", "STATUS", "PROVIDER", "MODEL", "WORKSPACE", "TITLE"}
	rows := make([][]string, 200)
	for i := range rows {
		rows[i] = []string{
			fmt.Sprintf("se-%06d", i),
			"idle",
			"claude",
			"claude-sonnet-4-5",
			fmt.Sprintf("ws-%04d", i%20),
			fmt.Sprintf("Implement feature #%d with full coverage", i),
		}
	}
	var buf bytes.Buffer
	buf.Grow(32 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeTable(&buf, headers, rows)
	}
}

func BenchmarkOneLineLong(b *testing.B) {
	s := strings.Repeat("error while running build step:\n\tcompiling module/subpkg/file.go with flags -v -race\n", 60)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = OneLine(s, 120)
	}
}

func BenchmarkOneLineShortClean(b *testing.B) {
	s := "Refactor agent command output formatting"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = OneLine(s, 120)
	}
}

func TestOneLineParity(t *testing.T) {
	ref := func(s string, max int) string {
		s = strings.Join(strings.Fields(s), " ")
		r := []rune(s)
		if len(r) > max {
			return string(r[:max]) + "…"
		}
		return s
	}
	cases := []struct {
		s   string
		max int
	}{
		{"", 10},
		{"   \t\n  ", 10},
		{"hello", 5},
		{"hello", 4},
		{"hello   ", 5},
		{"hello   world", 5},
		{"hello   world", 11},
		{"hello   world!", 11},
		{"hello\n\tworld  foo", 10},
		{"  日本語\tテスト  文字列  ", 6},
		{"  日本語\tテスト  ", 7},
		{"non-empty", 0},
		{"  ", 0},
	}
	for _, tc := range cases {
		got, want := OneLine(tc.s, tc.max), ref(tc.s, tc.max)
		if got != want {
			t.Errorf("OneLine(%q, %d) = %q, want %q", tc.s, tc.max, got, want)
		}
	}
}

func TestQuietIDsFastMatchesJSON(t *testing.T) {
	sessions := makeBenchmarkSessions(5)
	got := quietIDs(sessions)
	want := quietIDsViaJSON(sessions)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("struct slice mismatch: got %v want %v", got, want)
	}
	single := protocol.SessionReloadResponse{Session: sessions[0]}
	if g, w := quietIDs(single), quietIDsViaJSON(single); strings.Join(g, ",") != strings.Join(w, ",") {
		t.Fatalf("single struct mismatch: got %v want %v", g, w)
	}
}

func TestCellRuneWidthSWARParity(t *testing.T) {
	ref := func(s string) (int, bool, bool) {
		ascii := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == 0xff {
				return 0, false, false
			}
			if c >= 0x80 {
				ascii = false
			}
		}
		if ascii {
			return len(s), true, true
		}
		return len([]rune(s)), false, true
	}
	samples := []string{
		"", "a", "1234567", "12345678", "123456789",
		"Implement feature #123 with full coverage",
		"prefix\twith-tab",
		"01234567\nnewline",
		"01234567\x01ctrl-ok-in-tabwriter",
		"01234567\x1funit-sep",
		"01234567\xffbad",
		"日本語テスト文字列",
		"ascii-prefix-日本語-suffix",
	}
	for _, s := range samples {
		gw, ga, gok := cellRuneWidth(s)
		ww, wa, wok := ref(s)
		if gw != ww || ga != wa || gok != wok {
			t.Errorf("cellRuneWidth(%q) = (%d,%v,%v), want (%d,%v,%v)", s, gw, ga, gok, ww, wa, wok)
		}
	}
}
