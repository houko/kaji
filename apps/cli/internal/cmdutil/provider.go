//go:build !js

package cmdutil

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SplitProviderModel splits "provider/model"; the model may hold slashes of its own and is "" when only a provider is named.
func SplitProviderModel(ref string) (provider, model string) {
	provider, model, _ = strings.Cut(strings.TrimSpace(ref), "/")
	return strings.ToLower(provider), model
}

// FindProvider returns the daemon's provider with this ID.
func FindProvider(ctx context.Context, cl *client.Client, id string) (protocol.ProviderSnapshotEntry, error) {
	list, err := cl.ListProviders(ctx)
	if err != nil {
		return protocol.ProviderSnapshotEntry{}, err
	}
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range list {
		if p.Provider == id {
			return p, nil
		}
	}
	return protocol.ProviderSnapshotEntry{}, fmt.Errorf("unknown provider %q (see kaji provider ls)", id)
}

// CheckProviderChoice rejects a model or thinking level the provider does not list. Without a catalog, or a thinking level without a model, there is nothing to check against.
func CheckProviderChoice(p protocol.ProviderSnapshotEntry, model, thinking string) error {
	if model == "" || len(p.Models) == 0 {
		return nil
	}
	i := slices.IndexFunc(p.Models, func(m protocol.AgentModelDefinition) bool { return m.ID == model || slices.Contains(m.Aliases, model) })
	if i < 0 {
		return fmt.Errorf("%s has no model %q (see kaji provider models %s)", p.Provider, model, p.Provider)
	}
	options := p.Models[i].ThinkingOptions
	if thinking == "" || len(options) == 0 || slices.ContainsFunc(options, func(o protocol.AgentSelectOption) bool { return o.ID == thinking }) {
		return nil
	}
	return fmt.Errorf("model %s has no thinking option %q (see kaji provider models %s --thinking)", model, thinking, p.Provider)
}
