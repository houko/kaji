package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func aliasProvider() protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "claude",
		Models: []protocol.AgentModelDefinition{
			{ID: "opus", Label: "Opus", IsDefault: true, ThinkingOptions: []protocol.AgentSelectOption{{ID: "medium", Label: "Medium"}}, DefaultThinkingOptionID: "medium"},
			{ID: "sonnet", Label: "Sonnet"},
		},
		Controls: []protocol.AgentOptionControl{
			{Key: "fast_mode", Models: []string{"opus"}, ModelPrefixes: []string{"claude-opus-"}},
			{Key: "every"},
		},
	}
}

func TestControlsForModelByPrefix(t *testing.T) {
	for model, want := range map[string]int{"opus": 2, "claude-opus-5-5": 2, "sonnet": 1, "claude-sonnet-5-5": 1, "": 1} {
		if got := ControlsForModel(aliasProvider(), model); len(got) != want {
			t.Errorf("%q has %d controls, want %d", model, len(got), want)
		}
	}
}

func TestVisibleModelsIgnoresACurationOfGoneModels(t *testing.T) {
	p := aliasProvider()
	p.ShownModels = []string{"claude-opus-5-5"}
	if got := VisibleModels(p, "opus"); len(got) != 2 {
		t.Fatalf("models = %+v, want every model", got)
	}
	p.ShownModels = []string{"claude-opus-5-5", "sonnet"}
	if got := VisibleModels(p, ""); len(got) != 1 || got[0].ID != "sonnet" {
		t.Fatalf("models = %+v, want sonnet", got)
	}
}

func TestComposerNamesAnUnlistedModel(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Providers.Set([]protocol.ProviderSnapshotEntry{aliasProvider()})
	s.ComposerProvider.Set("claude")
	for id, want := range map[string]string{"": "Opus", "sonnet": "Sonnet", "claude-sonnet-5-5": "claude-sonnet-5-5"} {
		s.ComposerModel.Set(id)
		m := core.Untracked(s.Scope, s.ComposerModelEntry)
		if m == nil || m.Label != want {
			t.Fatalf("model %q shows %+v, want %q", id, m, want)
		}
	}
}
