package state

import "testing"

func TestParseComposeLink(t *testing.T) {
	for link, want := range map[string][2]bool{
		composeLink:                     {false, true},
		dictateLink:                     {true, true},
		"kaji://compose/":               {false, true},
		"kaji://compose/else":           {},
		"kaji://new":                    {},
		"kaji://session/compose":        {},
		"https://compose/?dictate=1":    {},
		"kaji://pair?offer=compose":     {},
		"kaji://compose?dictate=please": {false, true},
	} {
		if dictate, ok := ParseComposeLink(link); dictate != want[0] || ok != want[1] {
			t.Errorf("%s: dictate %v, ok %v", link, dictate, ok)
		}
	}
}
