//go:build !js

package workspace

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func TestRevealSelection(t *testing.T) {
	text := []string{"package a", "", "func 水() {}", "}"}
	at := func(line, column int) editor.Position { return editor.Position{Line: line, Column: column} }
	for name, c := range map[string]struct {
		reveal       state.EditorReveal
		anchor, head editor.Position
	}{
		"search match":              {state.EditorReveal{Line: 3, Column: 5, Length: 1}, at(2, 5), at(2, 6)},
		"line":                      {state.EditorReveal{Line: 3, EndLine: 3}, at(2, 0), at(2, 11)},
		"line and column":           {state.EditorReveal{Line: 3, Column: 5, EndLine: 3}, at(2, 5), at(2, 11)},
		"column past the line":      {state.EditorReveal{Line: 1, Column: 40, EndLine: 1}, at(0, 0), at(0, 9)},
		"lines":                     {state.EditorReveal{Line: 1, EndLine: 3}, at(0, 0), at(2, 11)},
		"range with columns":        {state.EditorReveal{Line: 1, Column: 8, EndLine: 3, EndColumn: 4}, at(0, 8), at(2, 4)},
		"empty line":                {state.EditorReveal{Line: 2, EndLine: 2}, at(1, 0), at(1, 0)},
		"past the end of the file":  {state.EditorReveal{Line: 90, EndLine: 90}, at(3, 0), at(3, 1)},
		"ends past the end of file": {state.EditorReveal{Line: 3, EndLine: 90}, at(2, 0), at(3, 1)},
	} {
		got := revealSelection(c.reveal, len(text), func(i int) string { return text[i] })
		if got.Anchor != c.anchor || got.Head != c.head {
			t.Errorf("%s selects %+v, want %+v to %+v", name, got, c.anchor, c.head)
		}
	}
}

func TestReferencesWithRangesAreFound(t *testing.T) {
	text := "See `pkg/a.go:12-20`, `pkg/a.go#L4`, `App.swift:3:7` and `10:30`."
	want := []string{"pkg/a.go:12-20", "pkg/a.go#L4", "App.swift:3:7"}
	if got := extractFileLinkTokens(text); !slices.Equal(got, want) {
		t.Errorf("found %s, want %s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
}
