package protocol

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

func TestParseSearchQuery(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 12, 3, 15, 30, 0, 0, loc)
	midnight := time.Date(2026, 12, 3, 0, 0, 0, 0, loc)
	yes, no := true, false
	tests := []struct {
		name  string
		query string
		want  SearchQuery
		warns []SearchWarning
	}{
		{name: "terms", query: "Fix  Login", want: SearchQuery{Terms: []string{"fix", "login"}}},
		{name: "phrase and negation", query: `"rate  Limit" -retry -"flaky test"`, want: SearchQuery{Terms: []string{"rate limit"}, Exclude: []string{"retry", "flaky test"}}},
		{name: "accents and width fold", query: "Café ＡＢＣ", want: SearchQuery{Terms: []string{"cafe", "abc"}}},
		{name: "kana voicing marks stay", query: "が", want: SearchQuery{Terms: []string{"が"}}},
		{name: "in", query: "in:title in:messages in:tools foo", want: SearchQuery{Terms: []string{"foo"}, Kinds: []string{SearchKindTitle, SearchKindMessage, SearchKindTool}}},
		{name: "session fields", query: "provider:Claude model:opus status:running status:attention parent:se-1", want: SearchQuery{Providers: []string{"claude"}, Models: []string{"opus"}, Statuses: []string{"running", "attention"}, Parents: []string{"se-1"}}},
		{name: "workspace fields", query: `workspace:"Payments API" project:kaji label:urgent pinned:true`, want: SearchQuery{Workspaces: []string{"Payments API"}, Projects: []string{"kaji"}, Labels: []string{"urgent"}, Pinned: &yes}},
		{name: "pinned false", query: "pinned:false", want: SearchQuery{Pinned: &no}},
		{name: "archived", query: "archived:any", want: SearchQuery{Archived: SearchArchivedAny}},
		{name: "file and pr", query: "file:src/**/*.ts pr:#42", want: SearchQuery{Files: []string{"src/**/*.ts"}, PR: "42"}},
		{name: "pr true", query: "pr:true", want: SearchQuery{PR: "true"}},
		{name: "relative dates", query: "after:3d before:today", want: SearchQuery{After: now.AddDate(0, 0, -3), Before: midnight}},
		{name: "hours weeks yesterday", query: "after:24h before:2w", want: SearchQuery{After: now.Add(-24 * time.Hour), Before: now.AddDate(0, 0, -14)}},
		{name: "yesterday", query: "after:yesterday", want: SearchQuery{After: midnight.AddDate(0, 0, -1)}},
		{name: "iso dates", query: "after:2026-11-01 before:2026-11-02T10:00:00Z", want: SearchQuery{After: time.Date(2026, 11, 1, 0, 0, 0, 0, loc), Before: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}},
		{name: "commit warns", query: "commit:abc123", want: SearchQuery{Commits: []string{"abc123"}}, warns: []SearchWarning{{Code: SearchWarnCommitUnindexed, Token: "commit:abc123"}}},
		{name: "unknown field is text", query: "author:me fix", want: SearchQuery{Terms: []string{"author:me", "fix"}}, warns: []SearchWarning{{Code: SearchWarnUnknownField, Token: "author:me"}}},
		{name: "invalid values", query: "status:sleeping after:soon archived:maybe pr:x in:files", want: SearchQuery{}, warns: []SearchWarning{{SearchWarnInvalidValue, "status:sleeping"}, {SearchWarnInvalidValue, "after:soon"}, {SearchWarnInvalidValue, "archived:maybe"}, {SearchWarnInvalidValue, "pr:x"}, {SearchWarnInvalidValue, "in:files"}}},
		{name: "negated field", query: "-provider:codex", want: SearchQuery{}, warns: []SearchWarning{{SearchWarnInvalidValue, "-provider:codex"}}},
		{name: "field being typed", query: "provider: foo", want: SearchQuery{Terms: []string{"foo"}}},
		{name: "unknown field being typed", query: "pro:", want: SearchQuery{Terms: []string{"pro:"}}},
		{name: "urls and times stay text", query: "https://example.com/x 10:30", want: SearchQuery{Terms: []string{"https://example.com/x", "10:30"}}},
		{name: "lone dash", query: "a - b", want: SearchQuery{Terms: []string{"a", "-", "b"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, warns := ParseSearchQuery(tc.query, now)
			want := tc.want
			if want.Archived == "" {
				want.Archived = SearchArchivedFalse
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("ParseSearchQuery(%q)\n got %+v\nwant %+v", tc.query, got, want)
			}
			if !reflect.DeepEqual(warns, tc.warns) {
				t.Fatalf("warnings of %q: got %+v, want %+v", tc.query, warns, tc.warns)
			}
		})
	}
}

func TestSearchWarningWording(t *testing.T) {
	if got := (SearchWarning{Code: SearchWarnCommitUnindexed, Token: "commit:abc"}).String(); got != "commit: needs commit trailers" {
		t.Fatalf("commit warning: %q", got)
	}
}

func TestMatchSearchPath(t *testing.T) {
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"src/x.ts", "src/x.ts", true},
		{"./src/x.ts", "src/x.ts", true},
		{"src", "src/a/x.ts", true},
		{"src/", "src/a/x.ts", true},
		{"sr", "src/x.ts", false},
		{"src/**/*.ts", "src/a/b/x.ts", true},
		{"src/*.ts", "src/a/x.ts", false},
		{"x.ts", "src/a/x.ts", true},
		{"*.go", "pkg/agent/manager.go", true},
		{"*.go", "pkg/agent/manager.ts", false},
		{"pkg/*.go", "cmd/x.go", false},
	}
	for _, tc := range tests {
		if got := MatchSearchPath(tc.pattern, tc.path); got != tc.want {
			t.Errorf("MatchSearchPath(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
	if p := SearchPathPrefix("src/a/**/*.ts"); p != "src/a/" {
		t.Errorf("prefix: %q", p)
	}
	if p := SearchPathPrefix("*.ts"); p != "" {
		t.Errorf("bare glob prefix: %q", p)
	}
}

func TestSearchSnippet(t *testing.T) {
	text := "Long preamble that goes on and on before the point. Then the Café opened at noon and everyone came in for lunch."
	got := SearchSnippet(text, []string{"cafe"}, 30)
	if !strings.Contains(got, "Café") || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || strings.Contains(got, "preamble") {
		t.Fatalf("snippet should center on the accented match: %q", got)
	}
	if got := SearchSnippet("short   text", []string{"zzz"}, 40); got != "short text" {
		t.Fatalf("no match keeps the start: %q", got)
	}
}

func TestNormalizeSearchTextParity(t *testing.T) {
	ref := transform.Chain(norm.NFKD, runes.Remove(runes.Predicate(isFoldedMark)), norm.NFC, cases.Fold())
	inputs := []string{
		"",
		"   \t\n  ",
		"plain ascii already clean",
		"  Mixed   CASE\tASCII\n  ",
		"Café résumé naïve",
		"日本語テスト がぎぐげご ぱぴぷぺぽ ＡＢＣ１２３",
		"Straße ÜBER ΩMEGA İstanbul",
		"e\u0301 \u3000 fullwidth\u00a0space  end",
		strings.Repeat("Café résumé naïve 日本語テスト がぎぐげご ＡＢＣ１２３  whitespace\t\n", 10),
	}
	for _, in := range inputs {
		ref.Reset()
		folded, _, err := transform.String(ref, in)
		if err != nil {
			t.Fatalf("ref transform(%q): %v", in, err)
		}
		want := strings.Join(strings.Fields(folded), " ")
		if got := NormalizeSearchText(in); got != want {
			t.Errorf("NormalizeSearchText(%q) = %q, want %q", in, got, want)
		}
	}
}
