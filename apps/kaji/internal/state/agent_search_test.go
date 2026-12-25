package state

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSearchMatchesSplitsAndFoldsTerms(t *testing.T) {
	if !SearchMatches("  CAFE   REVIEW ", "Café review", "feature branch") {
		t.Fatal("expected folded terms to match across fields")
	}
	if SearchMatches("review missing", "Café review", "feature branch") {
		t.Fatal("unexpected match for a missing term")
	}
}

func TestWorkspaceSearchMatchesIncludesAgentIdentity(t *testing.T) {
	workspace := protocol.Workspace{ID: "ws", Title: "API cleanup", Branch: "feature/api"}
	sessions := []protocol.SessionSnapshot{{WorkspaceID: "ws", Title: "Codex reviewer", Provider: "codex", Model: "gpt-5"}}
	if !WorkspaceSearchMatches("reviewer gpt-5", workspace, "Backend", sessions) {
		t.Fatal("expected agent fields to be searchable")
	}
	if WorkspaceSearchMatches("other", workspace, "Backend", sessions) {
		t.Fatal("unexpected match from unrelated text")
	}
}

func TestSearchMatchesKeepsCJKTermsIntact(t *testing.T) {
	if !SearchMatches("修复 搜索", "修复搜索") {
		t.Fatal("expected CJK text to remain searchable without ASCII tokenization")
	}
}

func refSearchMatches(query string, fields ...string) bool {
	terms := SearchTerms(query)
	if len(terms) == 0 {
		return true
	}
	var hay strings.Builder
	for _, field := range fields {
		if field == "" {
			continue
		}
		if hay.Len() > 0 {
			hay.WriteByte(' ')
		}
		hay.WriteString(FoldSearchText(field))
	}
	text := hay.String()
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

func TestSearchMatcherParity(t *testing.T) {
	queries := []string{
		"",
		"   \t\n ",
		"api",
		"API",
		"feat/task-12",
		"  CAFE   REVIEW ",
		"café résumé",
		"修复 搜索",
		"foo foo bar",
		"one two three four five six seven eight nine ten",
		"missing",
		"gpt-5 claude",
	}
	fieldSets := [][]string{
		{"", ""},
		{"Task workspace 12", "feat/task-12", "/repo/proj/wt-12", "Summary output"},
		{"Café review", "feature\tbranch", "résumé notes"},
		{"修复搜索功能", "feat/search", "Codex reviewer"},
		{"one two three", "four five six", "seven eight", "nine ten"},
		{"foo bar", "baz"},
		{"claude sonnet", "gpt-5 codex"},
	}
	for _, q := range queries {
		m := NewSearchMatcher(q)
		for _, fs := range fieldSets {
			want := refSearchMatches(q, fs...)
			if got := SearchMatches(q, fs...); got != want {
				t.Errorf("SearchMatches(%q, %q) = %v, want %v", q, fs, got, want)
			}
			if got := m.Matches(fs...); got != want {
				t.Errorf("NewSearchMatcher(%q).Matches(%q) = %v, want %v", q, fs, got, want)
			}
			if len(fs) == 3 {
				if got := m.Matches3(fs[0], fs[1], fs[2]); got != want {
					t.Errorf("Matches3(%q, %q) = %v, want %v", q, fs, got, want)
				}
			}
			if len(fs) == 4 {
				if got := m.Matches4(fs[0], fs[1], fs[2], fs[3]); got != want {
					t.Errorf("Matches4(%q, %q) = %v, want %v", q, fs, got, want)
				}
			}
		}
	}

	// Verify >64 unique terms (slice fallback path).
	var many []string
	for i := 0; i < 70; i++ {
		many = append(many, fmt.Sprintf("tok%02d", i))
	}
	bigQuery := strings.Join(many, " ")
	hay1 := strings.Join(many[:35], " ")
	hay2 := strings.Join(many[35:], " ")
	if !SearchMatches(bigQuery, hay1, hay2) {
		t.Fatal("expected 70-term query to match across two fields")
	}
	if SearchMatches(bigQuery+" tok99", hay1, hay2) {
		t.Fatal("unexpected match for missing 71st term")
	}
}
