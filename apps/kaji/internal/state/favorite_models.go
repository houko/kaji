package state

import (
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// FavoriteModel is a model the user marked, with the provider that offers it.
type FavoriteModel struct {
	Provider protocol.ProviderSnapshotEntry
	Model    protocol.AgentModelDefinition
}

// ModelKey names a model of a provider.
func ModelKey(provider, model string) string { return provider + ":" + model }

// Key is the ModelKey of f.
func (f FavoriteModel) Key() string { return ModelKey(f.Provider.Provider, f.Model.ID) }

// FavoriteModels are the marked models that this host offers now, in the order they were marked (tracked). The others stay marked for the hosts that have them.
func (s *AppState) FavoriteModels() []FavoriteModel {
	marked := s.FavoriteModelKeys.Get()
	if len(marked) == 0 {
		return nil
	}
	var out []FavoriteModel
	for _, p := range s.Providers.Get() {
		if !p.Enabled || p.Status == protocol.ProviderStatusUnavailable {
			continue
		}
		for _, m := range p.Models {
			if slices.Contains(marked, ModelKey(p.Provider, m.ID)) {
				out = append(out, FavoriteModel{Provider: p, Model: m})
			}
		}
	}
	slices.SortFunc(out, func(a, b FavoriteModel) int {
		return slices.Index(marked, a.Key()) - slices.Index(marked, b.Key())
	})
	return out
}

// IsFavoriteModel reports whether the model is marked (tracked).
func (s *AppState) IsFavoriteModel(provider, model string) bool {
	return slices.Contains(s.FavoriteModelKeys.Get(), ModelKey(provider, model))
}

// ToggleFavoriteModel marks a model, or takes its mark away.
func (s *AppState) ToggleFavoriteModel(provider, model string) {
	key := ModelKey(provider, model)
	s.FavoriteModelKeys.Update(func(keys []string) []string {
		if i := slices.Index(keys, key); i >= 0 {
			return slices.Delete(slices.Clone(keys), i, i+1)
		}
		return append(slices.Clone(keys), key)
	})
}
