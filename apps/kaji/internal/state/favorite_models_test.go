package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFavoriteModels(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.FavoriteModelKeys = core.NewPersisted(s.Scope, "kaji.favoriteModels", []string(nil), core.PersistOptions{})
	s.ComposerProvider.Set("claude")
	s.ComposerModel.Set("opus")
	s.ComposerMode.Set("plan")
	thinks := []protocol.AgentSelectOption{{ID: "low"}, {ID: "high"}}
	s.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "claude", Enabled: true, Models: []protocol.AgentModelDefinition{{ID: "opus", Label: "Opus"}, {ID: "haiku", Label: "Haiku"}}, Modes: []protocol.SessionMode{{ID: "plan"}}},
		{Provider: "codex", Enabled: true, DefaultModeID: "auto", Models: []protocol.AgentModelDefinition{{ID: "gpt", Label: "GPT", ThinkingOptions: thinks, DefaultThinkingOptionID: "high"}}, Modes: []protocol.SessionMode{{ID: "read-only"}, {ID: "auto"}}},
		{Provider: "off", Models: []protocol.AgentModelDefinition{{ID: "gpt"}}},
	})
	keys := func() (out []string) {
		for _, f := range s.FavoriteModels() {
			out = append(out, f.Key())
		}
		return out
	}
	for _, m := range [][2]string{{"codex", "gpt"}, {"off", "gpt"}, {"claude", "haiku"}, {"claude", "opus"}} {
		s.ToggleFavoriteModel(m[0], m[1])
	}
	s.ToggleFavoriteModel("claude", "opus")
	if got := keys(); !slices.Equal(got, []string{"codex:gpt", "claude:haiku"}) {
		t.Fatalf("offered %q", got)
	}
	if !s.IsFavoriteModel("off", "gpt") || s.IsFavoriteModel("claude", "opus") {
		t.Fatalf("marked %q", s.FavoriteModelKeys.Get())
	}

	// A model of another provider comes with a mode and a thinking level that exist there, in one change of the session.
	s.SelectModel("codex", "gpt")
	var req protocol.UpdateSessionRequest
	// The choice is remembered with a request of its own, which may come first.
	for d.next(t, &req).Type != protocol.MsgUpdateSessionReq {
		req = protocol.UpdateSessionRequest{}
	}
	if req.SessionID != "se-1" || req.Provider != "codex" || req.Model != "gpt" || req.Mode != "auto" || req.ThinkingOption != "high" {
		t.Fatalf("the session was asked for %+v", req)
	}
	if s.ComposerProvider.Get() != "codex" || s.ComposerModel.Get() != "gpt" || s.ComposerMode.Get() != "auto" {
		t.Fatalf("the composer is on %s %s %s", s.ComposerProvider.Get(), s.ComposerModel.Get(), s.ComposerMode.Get())
	}
}
