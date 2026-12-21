package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPromptsRecent(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	p := newPromptsState(cx, &AppState{Scope: cx})
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	names := func(list []protocol.SavedPrompt) []string {
		out := make([]string, len(list))
		for i, sp := range list {
			out[i] = sp.Name
		}
		return out
	}

	tests := []struct {
		name string
		list []protocol.SavedPrompt
		n    int
		want []string
	}{
		{name: "none saved", list: nil, n: 3, want: []string{}},
		{
			name: "built-in prompts are not saved ones",
			list: []protocol.SavedPrompt{{Name: "review", Scope: protocol.PromptScopeBuiltin}, {Name: "explain", Scope: protocol.PromptScopeBuiltin}},
			n:    3,
			want: []string{},
		},
		{
			name: "latest saved first, at most n",
			list: []protocol.SavedPrompt{
				{Name: "alpha", Scope: protocol.PromptScopeDaemon, UpdatedAt: day},
				{Name: "beta", Scope: protocol.PromptScopeRepo, UpdatedAt: day.Add(3 * time.Hour)},
				{Name: "delta", Scope: protocol.PromptScopeDaemon, UpdatedAt: day.Add(time.Hour)},
				{Name: "gamma", Scope: protocol.PromptScopeDaemon, UpdatedAt: day.Add(2 * time.Hour)},
				{Name: "review", Scope: protocol.PromptScopeBuiltin},
			},
			n:    3,
			want: []string{"beta", "gamma", "delta"},
		},
		{
			name: "an edited built-in counts, ties keep the list's order",
			list: []protocol.SavedPrompt{
				{Name: "notes", Scope: protocol.PromptScopeRepo},
				{Name: "review", Scope: protocol.PromptScopeDaemon, Shadows: []protocol.PromptScope{protocol.PromptScopeBuiltin}},
			},
			n:    3,
			want: []string{"notes", "review"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p.List.Set(tt.list)
			if got := names(p.Recent(tt.n)); !slices.Equal(got, tt.want) {
				t.Fatalf("Recent(%d) = %v, want %v", tt.n, got, tt.want)
			}
		})
	}
}
