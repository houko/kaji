//go:build !js

package chatapp

import (
	"slices"
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		text  string
		limit int
		want  []string
	}{
		{"", 10, nil},
		{"short", 10, []string{"short"}},
		{"one two three", 8, []string{"one two", "three"}},
		{"line one\nline two", 12, []string{"line one", "line two"}},
		{"abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		// Letters outside the basic plane count twice.
		{"\U0001d538\U0001d538\U0001d538", 4, []string{"\U0001d538\U0001d538", "\U0001d538"}},
	} {
		if got := split(c.text, c.limit); !slices.Equal(got, c.want) {
			t.Errorf("split(%q, %d) = %q, want %q", c.text, c.limit, got, c.want)
		}
	}
	long := strings.Repeat("word ", 3000)
	if got := strings.Join(split(long, 4096), " "); got != strings.TrimSpace(long) {
		t.Error("words were lost")
	}
}

func TestCutMention(t *testing.T) {
	for text, want := range map[string]string{
		"@Helper_bot what is new?":     "what is new?",
		"hey @helper_BOT, look":        "hey , look",
		"@helper_bot2 hello":           "",
		"@helper_bot2 and @helper_bot": "@helper_bot2 and",
		"no mention":                   "",
		"İ @helper_bot":                "İ",
	} {
		got, found := cutMention(text, "helper_bot")
		if found != (want != "") || found && got != want {
			t.Errorf("cutMention(%q) = %q, %v, want %q", text, got, found, want)
		}
	}
}
