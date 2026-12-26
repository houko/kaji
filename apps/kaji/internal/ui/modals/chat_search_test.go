package modals

import (
	"slices"
	"testing"

	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
)

func TestChatSearchSuggestions(t *testing.T) {
	providers := []string{"claude", "codex"}
	labels := []string{"Urgent", "Needs review"}
	labelsOf := func(query string) []string {
		var out []string
		for _, s := range formdata.ChatSearchSuggestions(query, providers, labels) {
			out = append(out, s.Label)
		}
		return out
	}
	tests := []struct {
		query string
		want  []string
	}{
		{"", nil},
		{"retry", nil},
		{"retry ", nil},
		{"pro:", []string{"provider:", "project:"}},
		{"fix a:", []string{"archived:", "after:"}},
		{"zzz:", nil},
		{"provider:", []string{"provider:claude", "provider:codex"}},
		{"provider:cl", []string{"provider:claude"}},
		{"provider:claude", nil},
		{"status:a", []string{"status:attention"}},
		{"label:", []string{"label:Urgent", `label:"Needs review"`}},
		{"-status:", nil},
		{"file:", nil},
	}
	for _, tc := range tests {
		if got := labelsOf(tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("suggestions for %q = %v, want %v", tc.query, got, tc.want)
		}
	}
	s := formdata.ChatSearchSuggestions("fix status:ru", providers, labels)
	if len(s) != 1 || s[0].Query != "fix status:running " {
		t.Fatalf("a value completes the token and moves on: %+v", s)
	}
	if s := formdata.ChatSearchSuggestions("fix pro:", providers, labels); s[0].Query != "fix provider:" {
		t.Fatalf("a field completes in place: %+v", s)
	}
}
