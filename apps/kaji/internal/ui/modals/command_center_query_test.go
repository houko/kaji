package modals

import (
	"slices"
	"testing"
)

func TestParsePaletteQuery(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		want        paletteQuery
	}{
		{"empty", "", paletteQuery{}},
		{"spaces only", "   ", paletteQuery{}},
		{"words", " fix  login ", paletteQuery{Text: "fix login"}},
		{"actions", ">ship", paletteQuery{Scope: scopeActions, Text: "ship"}},
		{"actions prefix alone", ">", paletteQuery{Scope: scopeActions}},
		{"actions after spaces", "  > ship it", paletteQuery{Scope: scopeActions, Text: "ship it"}},
		{"sessions", "@claude", paletteQuery{Scope: scopeSessions, Text: "claude"}},
		{"change requests and issues", "#91", paletteQuery{Scope: scopeForge, Text: "91"}},
		{"settings", ",auto", paletteQuery{Scope: scopeSettings, Text: "auto"}},
		{"settings keep the case of their words", ",Auto Review", paletteQuery{Scope: scopeSettings, Text: "Auto Review"}},
		{"a prefix later in the query is a word", "fix >ship", paletteQuery{Text: "fix >ship"}},
		{"archived", "is:archived", paletteQuery{Scope: scopeWorkspaces, Archived: true}},
		{"archived ignores case", "IS:Archived login", paletteQuery{Scope: scopeWorkspaces, Text: "login", Archived: true}},
		{"label", "label:Bug", paletteQuery{Scope: scopeWorkspaces, Labels: []string{"bug"}}},
		{"empty label", "label:", paletteQuery{Scope: scopeWorkspaces, Labels: []string{""}}},
		{"host and words", "api host:Mac", paletteQuery{Scope: scopeWorkspaces, Text: "api", Hosts: []string{"mac"}}},
		{"filters combine", "label:ui label:p1 host:studio is:archived x", paletteQuery{Scope: scopeWorkspaces, Text: "x", Labels: []string{"ui", "p1"}, Hosts: []string{"studio"}, Archived: true}},
		{"other is: values are words", "is:open", paletteQuery{Text: "is:open"}},
		{"a filter after a prefix is the prefix's word", ",label:x", paletteQuery{Scope: scopeSettings, Text: "label:x"}},
		{"single word fast path", "auth", paletteQuery{Text: "auth"}},
		{"two words single space fast path", "auth fix", paletteQuery{Text: "auth fix"}},
		{"tabs normalized", "auth\tfix", paletteQuery{Text: "auth fix"}},
		{"prefixed double space", ">  ship   it ", paletteQuery{Scope: scopeActions, Text: "ship it"}},
		{"non-ascii whitespace", "auth\u00a0fix", paletteQuery{Text: "auth fix"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parsePaletteQuery(tc.query)
			if got.Scope != tc.want.Scope || got.Text != tc.want.Text || got.Archived != tc.want.Archived || !slices.Equal(got.Labels, tc.want.Labels) || !slices.Equal(got.Hosts, tc.want.Hosts) {
				t.Errorf("parsePaletteQuery(%q) = %+v, want %+v", tc.query, got, tc.want)
			}
			if got.Empty() != (tc.want.Scope == scopeAll && tc.want.Text == "") {
				t.Errorf("parsePaletteQuery(%q).Empty() = %v", tc.query, got.Empty())
			}
		})
	}
}

func TestMatchesAll(t *testing.T) {
	for _, tc := range []struct {
		values, names []string
		want          bool
	}{
		{nil, nil, true},
		{nil, []string{"Bug"}, true},
		{[]string{"bu"}, []string{"Bug", "UI"}, true},
		{[]string{"bug", "ui"}, []string{"Bug", "UI"}, true},
		{[]string{"bug", "p1"}, []string{"Bug", "UI"}, false},
		{[]string{""}, []string{"Bug"}, true},
		{[]string{""}, nil, false},
	} {
		if got := matchesAll(tc.values, tc.names); got != tc.want {
			t.Errorf("matchesAll(%q, %q) = %v, want %v", tc.values, tc.names, got, tc.want)
		}
	}
}

func TestDigitTargetOnlyWhileTheQueryIsEmpty(t *testing.T) {
	needs := []string{"ws-a", "ws-b", "ws-c", "ws-d", "ws-e", "ws-f", "ws-g"}
	for _, tc := range []struct {
		query string
		n     int
		want  string
	}{
		{"", 1, "ws-a"},
		{"", 2, "ws-b"},
		{"", 6, "ws-f"},
		// Only six rows are numbered.
		{"", 7, ""},
		{"", 0, ""},
		// Any text in the field, a space too, makes a digit text.
		{"a", 1, ""},
		{" ", 1, ""},
		{">", 1, ""},
	} {
		if got := digitTarget(tc.query, needs, tc.n); got != tc.want {
			t.Errorf("digitTarget(%q, %d) = %q, want %q", tc.query, tc.n, got, tc.want)
		}
	}
	if got := digitTarget("", needs[:2], 3); got != "" {
		t.Errorf("digit 3 with two rows opens %q", got)
	}
}
